import { useState } from 'react';
import { ArrowRight, Eye, EyeOff, KeyRound, Radar, ShieldCheck } from 'lucide-react';

export default function Login({ onSubmit, error, busy }) {
  const [token, setToken] = useState('');
  const [visible, setVisible] = useState(false);

  function handleSubmit(event) {
    event.preventDefault();
    const trimmed = token.trim();
    if (trimmed) onSubmit(trimmed);
  }

  return (
    <main className="login-shell">
      <div className="login-art" aria-hidden="true">
        <div className="login-sweep" />
        <svg viewBox="0 0 400 400" focusable="false">
          <circle cx="200" cy="200" r="186" className="login-ring" />
          <circle cx="200" cy="200" r="144" className="login-ring" />
          <circle cx="200" cy="200" r="102" className="login-ring" />
          <circle cx="200" cy="200" r="60" className="login-ring" />
          <path className="login-pulse" pathLength="1" d="M8 200 H112 L138 148 L168 254 L196 170 L220 200 H392" />
        </svg>
      </div>

      <form className="login-card" onSubmit={handleSubmit}>
        <div className="login-brand">
          <div className="brand-mark" aria-hidden="true">
            <Radar size={21} strokeWidth={1.9} />
          </div>
          <span className="brand-name">Watchtower</span>
        </div>
        <h1>Sign in to your dashboard</h1>
        <p className="muted">
          Use the dashboard API token configured on the collector (<code>WATCHTOWER_API_TOKEN</code>).
          The token stays in this tab&apos;s <code>sessionStorage</code> only.
        </p>
        <label htmlFor="api-token">Dashboard token</label>
        <div className="token-field">
          <KeyRound size={16} strokeWidth={1.9} className="token-icon" aria-hidden="true" />
          <input
            id="api-token"
            name="token"
            type={visible ? 'text' : 'password'}
            autoComplete="off"
            autoFocus
            placeholder="Paste token"
            value={token}
            onChange={(event) => setToken(event.target.value)}
            spellCheck="false"
          />
          <button
            type="button"
            className="token-toggle"
            onClick={() => setVisible((value) => !value)}
            aria-label={visible ? 'Hide token' : 'Show token'}
            aria-pressed={visible}
            title={visible ? 'Hide token' : 'Show token'}
          >
            {visible ? <EyeOff size={16} strokeWidth={1.9} aria-hidden="true" /> : <Eye size={16} strokeWidth={1.9} aria-hidden="true" />}
          </button>
        </div>
        {error ? (
          <p className="form-error" role="alert">
            {error}
          </p>
        ) : null}
        <button className="primary-button" type="submit" disabled={busy || !token.trim()}>
          <span>{busy ? 'Checking…' : 'Open dashboard'}</span>
          <ArrowRight size={16} strokeWidth={2} aria-hidden="true" />
        </button>
        <p className="fine-print">
          <ShieldCheck size={14} strokeWidth={1.9} aria-hidden="true" />
          <span>Read-only API. Nothing is sent anywhere except this Watchtower origin.</span>
        </p>
      </form>
    </main>
  );
}
