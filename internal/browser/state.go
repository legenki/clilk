package browser

import (
	"context"
	"encoding/json"
	"time"
)

// PageState is browser state that lives outside the project's code but changes
// what the page does: feature flags in localStorage, a session, a service
// worker serving cached files. Agents reading the code cannot see it; in the
// fm benchmark a localStorage flag that switched on a buggy code path was
// missed in 14 of 15 runs because the evidence did not include it.
//
// Values whose key looks secret (token, auth, session, password, key, ...)
// are replaced by "(hidden)"; long values are cut to 60 characters.
type PageState struct {
	LocalStorage   [][2]string `json:"local_storage,omitempty"`
	SessionStorage [][2]string `json:"session_storage,omitempty"`
	ServiceWorkers []string    `json:"service_workers,omitempty"`
	Caches         []string    `json:"caches,omitempty"`
}

func (p *PageState) empty() bool {
	return p == nil || len(p.LocalStorage)+len(p.SessionStorage)+len(p.ServiceWorkers)+len(p.Caches) == 0
}

const pageStateJS = `(async () => {
  const secret = (k) => /token|secret|auth|session|passw|jwt|apikey|api_key|cookie|credential|bearer/i.test(k);
  const dump = (s) => {
    const out = [];
    try {
      for (let i = 0; i < s.length && out.length < 20; i++) {
        const k = s.key(i);
        let v = String(s.getItem(k));
        if (secret(k)) v = '(hidden)';
        else if (v.length > 60) v = v.slice(0, 60) + '…';
        out.push([k, v]);
      }
    } catch (e) {}
    return out;
  };
  let sw = [];
  try { sw = (await navigator.serviceWorker.getRegistrations()).map((r) => r.scope); } catch (e) {}
  let cs = [];
  try { cs = await caches.keys(); } catch (e) {}
  return JSON.stringify({ local_storage: dump(localStorage), session_storage: dump(sessionStorage), service_workers: sw, caches: cs });
})()`

// parsePageState decodes the JSON string pageStateJS returns.
func parsePageState(v any) *PageState {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	var st PageState
	if err := json.Unmarshal([]byte(s), &st); err != nil || st.empty() {
		return nil
	}
	return &st
}

// pageState reads PageState from the tab; nil when empty, not allowed or failing.
func (s *BridgeServer) pageState(ctx context.Context, contextID string) *PageState {
	if s.guard(ctx, contextID) != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	res, err := s.bidi.Evaluate(cctx, contextID, pageStateJS, true)
	if err != nil || res == nil || !res.OK {
		return nil
	}
	return parsePageState(res.Value)
}
