// Command collector is Watchtower's node-local UDP receiver, cgroup sampler,
// Postgres writer and dashboard API in one small Go binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"watchtower/internal/api"
	"watchtower/internal/cgroup"
	"watchtower/internal/fpm"
	"watchtower/internal/ingest"
	"watchtower/internal/model"
	"watchtower/internal/profiling"
	"watchtower/internal/ring"
	"watchtower/internal/rollup"
	"watchtower/internal/store"
	"watchtower/migrations"
)

type config struct {
	udpAddr         string
	httpAddr        string
	databaseURL     string
	apiToken        string
	ingestToken     string
	ringCapacity    int
	flushInterval   time.Duration
	sampleInterval  time.Duration
	cgroupPath      string
	fpmStatusURL    string
	podName         string
	namespace       string
	nodeName        string
	rollupRetention int
	sampleRetention int
	dbMaxConns      int32
	logLevel        slog.Level
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "watchtower-collector:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.logLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	poolCfg, err := pgxpool.ParseConfig(cfg.databaseURL)
	if err != nil {
		return fmt.Errorf("parse WATCHTOWER_DATABASE_URL: %w", err)
	}
	poolCfg.MaxConns = cfg.dbMaxConns
	poolCfg.MinConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("create database pool: %w", err)
	}
	defer pool.Close()

	pingCtx, cancelPing := context.WithTimeout(ctx, 15*time.Second)
	err = pool.Ping(pingCtx)
	cancelPing()
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}

	migrateCtx, cancelMigrate := context.WithTimeout(ctx, 60*time.Second)
	err = store.Migrate(migrateCtx, pool, migrations.FS)
	cancelMigrate()
	if err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	partitionCtx, cancelPartition := context.WithTimeout(ctx, 20*time.Second)
	err = store.EnsurePartitions(partitionCtx, pool, time.Now().UTC())
	cancelPartition()
	if err != nil {
		return fmt.Errorf("ensure partitions: %w", err)
	}

	packets := ring.New[*model.Packet](cfg.ringCapacity)
	udpSrv, err := ingest.NewUDPServer(cfg.udpAddr, packets, logger)
	if err != nil {
		return err
	}
	defer udpSrv.Close()

	pgStore := store.NewPostgres(pool)
	apiSrv, err := api.New(pgStore, cfg.apiToken, logger)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	apiSrv.Register(mux)
	mux.Handle("/v1/ingest", ingest.NewBatchHandler(packets, cfg.ingestToken, logger))
	if cfg.ingestToken != "" {
		profiling.NewHandler(pgStore, cfg.ingestToken, logger).Register(mux)
	}

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	httpLn, err := net.Listen("tcp", cfg.httpAddr)
	if err != nil {
		return fmt.Errorf("listen HTTP on %q: %w", cfg.httpAddr, err)
	}

	sampler := cgroup.NewSampler(cfg.cgroupPath, cfg.podName, cfg.namespace, cfg.nodeName)

	logger.Info("watchtower collector starting",
		"udp_addr", cfg.udpAddr,
		"http_addr", cfg.httpAddr,
		"ring_capacity", cfg.ringCapacity,
		"flush_interval", cfg.flushInterval.String(),
		"sample_interval", cfg.sampleInterval.String(),
		"pod", cfg.podName,
		"namespace", cfg.namespace,
		"node", cfg.nodeName,
		"ingest_endpoint", cfg.ingestToken != "",
		"fpm_status_scrape", cfg.fpmStatusURL != "",
	)

	serveErr := make(chan error, 2)
	go func() {
		if err := udpSrv.Serve(ctx); err != nil {
			serveErr <- fmt.Errorf("udp server: %w", err)
		}
	}()
	go func() {
		if err := httpSrv.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("http server: %w", err)
		}
	}()

	go flushLoop(ctx, packets, pgStore, cfg.flushInterval, logger)
	go sampleLoop(ctx, sampler, pgStore, cfg.fpmStatusURL, cfg.sampleInterval, logger)
	go maintenanceLoop(ctx, pool, cfg.rollupRetention, cfg.sampleRetention, logger)

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-serveErr:
	}
	stop()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http shutdown did not complete cleanly", "error", err)
	}
	cancelShutdown()
	_ = udpSrv.Close()

	// Drain whatever is already sitting in the ring before exiting.
	flushOnce(packets, pgStore, logger, true)
	logger.Info("watchtower collector stopped",
		"udp_received", udpSrv.Received(),
		"udp_dropped", udpSrv.Dropped(),
		"ring_dropped", packets.Dropped(),
	)
	return runErr
}

func flushLoop(ctx context.Context, packets *ring.Ring[*model.Packet], pg *store.Postgres, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			flushOnce(packets, pg, logger, false)
		}
	}
}

func flushOnce(packets *ring.Ring[*model.Packet], pg *store.Postgres, logger *slog.Logger, final bool) {
	items := packets.PopN(packets.Capacity())
	if len(items) == 0 {
		return
	}
	batch := rollup.NewBatch()
	receivedAt := time.Now().UTC()
	for _, packet := range items {
		batch.Add(packet, receivedAt)
	}

	writeCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := pg.ApplyBatch(writeCtx, batch); err != nil {
		// Fail open: the batch was already removed from the bounded ring, so the
		// collector keeps accepting new traffic instead of growing without bound.
		logger.Error("storage flush failed; dropping batch",
			"packets", len(items), "rollups", len(batch.Rollups),
			"sql_rollups", len(batch.SQL), "samples", len(batch.Samples), "error", err,
		)
		return
	}
	logger.Debug("flushed packets",
		"packets", len(items), "rollups", len(batch.Rollups),
		"sql_rollups", len(batch.SQL), "samples", len(batch.Samples),
		"ring_dropped", packets.Dropped(), "final", final,
	)
}

func sampleLoop(ctx context.Context, sampler *cgroup.Sampler, pg *store.Postgres, fpmURL string, interval time.Duration, logger *slog.Logger) {
	client := &http.Client{Timeout: time.Second}

	collect := func() {
		metric, err := sampler.Sample(time.Now().UTC())
		if errors.Is(err, cgroup.ErrWarmup) {
			return
		}
		if err != nil {
			logger.Debug("cgroup sample failed", "error", err)
			return
		}
		if fpmURL != "" {
			scrapeCtx, cancel := context.WithTimeout(ctx, time.Second)
			status, scrapeErr := fpm.Scrape(scrapeCtx, client, fpmURL)
			cancel()
			if scrapeErr != nil {
				if ctx.Err() == nil {
					logger.Debug("FPM status scrape failed", "error", scrapeErr)
				}
			} else if status != nil {
				if status.ActiveProcesses != nil {
					v := *status.ActiveProcesses
					metric.FPMActiveProcesses = &v
				}
				if status.ListenQueue != nil {
					v := *status.ListenQueue
					metric.FPMListenQueue = &v
				}
			}
		}
		writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := pg.InsertPodMetric(writeCtx, metric); err != nil {
			logger.Error("pod metric write failed", "error", err)
		}
	}

	collect() // prime the CPU counter baseline immediately
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			collect()
		}
	}
}

func maintenanceLoop(ctx context.Context, pool *pgxpool.Pool, rollupRetention, sampleRetention int, logger *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			maintCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			now := time.Now().UTC()
			if err := store.EnsurePartitions(maintCtx, pool, now); err != nil {
				logger.Error("partition maintenance failed", "error", err)
			}
			if err := store.DropOldPartitions(maintCtx, pool, now, rollupRetention, sampleRetention); err != nil {
				logger.Error("old partition cleanup failed", "error", err)
			}
			cancel()
		}
	}
}

func loadConfig() (config, error) {
	cfg := config{
		udpAddr:         env("WATCHTOWER_UDP_ADDR", ":9109"),
		httpAddr:        env("WATCHTOWER_HTTP_ADDR", ":9110"),
		databaseURL:     strings.TrimSpace(os.Getenv("WATCHTOWER_DATABASE_URL")),
		apiToken:        os.Getenv("WATCHTOWER_API_TOKEN"),
		ingestToken:     os.Getenv("WATCHTOWER_INGEST_TOKEN"),
		ringCapacity:    65536,
		flushInterval:   2 * time.Second,
		sampleInterval:  5 * time.Second,
		cgroupPath:      env("WATCHTOWER_CGROUP_PATH", "/sys/fs/cgroup"),
		fpmStatusURL:    strings.TrimSpace(os.Getenv("WATCHTOWER_FPM_STATUS_URL")),
		podName:         strings.TrimSpace(os.Getenv("POD_NAME")),
		namespace:       env("NAMESPACE", "default"),
		nodeName:        strings.TrimSpace(os.Getenv("NODE_NAME")),
		rollupRetention: 30,
		sampleRetention: 7,
		dbMaxConns:      4,
		logLevel:        slog.LevelInfo,
	}
	if cfg.databaseURL == "" {
		return cfg, errors.New("WATCHTOWER_DATABASE_URL is required")
	}
	if strings.TrimSpace(cfg.apiToken) == "" {
		return cfg, errors.New("WATCHTOWER_API_TOKEN is required (dashboard API refuses to start without auth)")
	}
	if cfg.podName == "" {
		if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
			cfg.podName = host
		} else {
			cfg.podName = "collector"
		}
	}
	if cfg.nodeName == "" {
		cfg.nodeName = env("HOST_IP", "")
	}

	var err error
	if cfg.ringCapacity, err = envInt("WATCHTOWER_RING_CAPACITY", cfg.ringCapacity); err != nil || cfg.ringCapacity < 1 {
		return cfg, fmt.Errorf("WATCHTOWER_RING_CAPACITY must be a positive integer")
	}
	if cfg.flushInterval, err = envDuration("WATCHTOWER_FLUSH_INTERVAL", cfg.flushInterval); err != nil || cfg.flushInterval < 100*time.Millisecond {
		return cfg, fmt.Errorf("WATCHTOWER_FLUSH_INTERVAL must be a duration of at least 100ms")
	}
	if cfg.sampleInterval, err = envDuration("WATCHTOWER_SAMPLE_INTERVAL", cfg.sampleInterval); err != nil || cfg.sampleInterval < 100*time.Millisecond {
		return cfg, fmt.Errorf("WATCHTOWER_SAMPLE_INTERVAL must be a duration of at least 100ms")
	}
	if cfg.rollupRetention, err = envInt("WATCHTOWER_ROLLUP_RETENTION_DAYS", cfg.rollupRetention); err != nil || cfg.rollupRetention < 1 {
		return cfg, fmt.Errorf("WATCHTOWER_ROLLUP_RETENTION_DAYS must be a positive integer")
	}
	if cfg.sampleRetention, err = envInt("WATCHTOWER_SAMPLE_RETENTION_DAYS", cfg.sampleRetention); err != nil || cfg.sampleRetention < 1 {
		return cfg, fmt.Errorf("WATCHTOWER_SAMPLE_RETENTION_DAYS must be a positive integer")
	}
	maxConns, err := envInt("WATCHTOWER_DB_MAX_CONNS", int(cfg.dbMaxConns))
	if err != nil || maxConns < 1 || maxConns > 64 {
		return cfg, fmt.Errorf("WATCHTOWER_DB_MAX_CONNS must be an integer between 1 and 64")
	}
	cfg.dbMaxConns = int32(maxConns)

	switch strings.ToLower(env("WATCHTOWER_LOG_LEVEL", "info")) {
	case "debug":
		cfg.logLevel = slog.LevelDebug
	case "info":
		cfg.logLevel = slog.LevelInfo
	case "warn", "warning":
		cfg.logLevel = slog.LevelWarn
	case "error":
		cfg.logLevel = slog.LevelError
	default:
		return cfg, errors.New("WATCHTOWER_LOG_LEVEL must be one of debug, info, warn, error")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	return strconv.Atoi(raw)
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	return time.ParseDuration(raw)
}
