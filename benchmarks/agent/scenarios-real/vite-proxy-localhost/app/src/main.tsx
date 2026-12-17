import React, { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';

type Usage = { inputTokens: number; outputTokens: number; totalTokens: number; requests: number };

// The token-usage panel: the frontend talks to the backend through Vite's /api proxy.
function UsagePanel() {
  const [usage, setUsage] = useState<Usage | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    fetch('/api/usage')
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
      .then(setUsage)
      .catch((e) => setError(e.message));
  }, []);
  if (error) return <p id="usage">Failed to load usage ({error})</p>;
  if (!usage) return <p id="usage">loading…</p>;
  return <p id="usage">{usage.totalTokens} tokens in {usage.requests} requests</p>;
}

createRoot(document.getElementById('root')!).render(<UsagePanel />);
