import { useState } from 'react';

export default function Login({ onSubmit, error, busy }) {
  const [token, setToken] = useState('');

  function handleSubmit(event) {
    event.preventDefault();
    const trimmed = token.trim();
    if (trimmed) onSubmit(trimmed);
  }

  return (
    <main className="login-shell">
      <form className="login-card" onSubmit={handleSubmit}>
        <div className="brand-mark" aria-hidden="true">
          <span />
        </div>
        <h1>Watchtower</h1>
        <p className="muted">
          Sign in with the dashboard API token configured on the collector (<code>WATCHTOWER_API_TOKEN</code>).
          The token is kept in this tab&apos;s <code>sessionStorage</code> only.
        </p>
        <label htmlFor="api-token">Dashboard token</label>
        <input
          id="api-token"
          name="token"
          type="password"
          autoComplete="off"
          autoFocus
          placeholder="Paste token"
          value={token}
          onChange={(event) => setToken(event.target.value)}
          spellCheck="false"
        />
        {error ? (
          <p className="form-error" role="alert">
            {error}
          </p>
        ) : null}
        <button className="primary-button" type="submit" disabled={busy || !token.trim()}>
          {busy ? 'Checking…' : 'Open dashboard'}
        </button>
        <p className="fine-print">Read-only API. Nothing is sent anywhere except this Watchtower origin.</p>
      </form>
    </main>
  );
}
