package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ProbeResult describes what the page looks like and how it responds, as text,
// for bugs that produce no error: something invisible on top of a button, a
// canvas that rendered a single flat colour. A screenshot shows these to a
// person or a vision model; a text-only model (or an agent saving tokens)
// needs them spelled out.
type ProbeResult struct {
	Viewport           string         `json:"viewport"`
	InteractiveChecked int            `json:"interactive_checked"`
	Covered            []ProbeCovered `json:"covered,omitempty"`
	Disabled           []ProbeElement `json:"disabled,omitempty"`
	Overlays           []ProbeOverlay `json:"overlays,omitempty"`
	Canvases           []ProbeCanvas  `json:"canvases,omitempty"`
	Findings           []string       `json:"findings,omitempty"`
	Error              string         `json:"error,omitempty"`
}

type ProbeElement struct {
	Element string `json:"element"`
	Label   string `json:"label,omitempty"`
}

type ProbeStyle struct {
	Position      string `json:"position"`
	ZIndex        string `json:"z_index"`
	PointerEvents string `json:"pointer_events"`
	Opacity       string `json:"opacity"`
	Size          string `json:"size"`
	Empty         bool   `json:"empty"`
}

type ProbeCovered struct {
	ProbeElement
	CoveredBy string `json:"covered_by"`
	ProbeStyle
}

type ProbeOverlay struct {
	Element      string `json:"element"`
	CoverPercent int    `json:"cover_percent"`
	ProbeStyle
}

type ProbeCanvas struct {
	Element  string       `json:"element"`
	Size     string       `json:"size"`
	Readable bool         `json:"readable"`
	Note     string       `json:"note,omitempty"`
	Uniform  bool         `json:"uniform,omitempty"`
	Distinct int          `json:"distinct,omitempty"` // distinct colour buckets among the samples
	Colors   []ProbeColor `json:"colors,omitempty"`
}

type ProbeColor struct {
	Hex     string `json:"hex"`
	Percent int    `json:"percent"`
}

const probeJS = `(() => {
  const vw = innerWidth, vh = innerHeight;
  const desc = (el) => {
    if (!el || !el.tagName) return String(el);
    let s = el.tagName.toLowerCase();
    if (el.id) s += '#' + el.id;
    const cls = (el.getAttribute('class') || '').trim().split(/\s+/).filter(Boolean).slice(0, 2);
    if (cls.length) s += '.' + cls.join('.');
    return s;
  };
  const label = (el) => (el.innerText || el.value || el.getAttribute('aria-label') || el.title || '').trim().slice(0, 40);
  const styleOf = (el) => {
    const cs = getComputedStyle(el), r = el.getBoundingClientRect();
    return { position: cs.position, z_index: cs.zIndex, pointer_events: cs.pointerEvents, opacity: cs.opacity,
             size: Math.round(r.width) + 'x' + Math.round(r.height),
             empty: el.children.length === 0 && !el.textContent.trim() };
  };

  const covered = [], disabled = [];
  let checked = 0;
  for (const el of document.querySelectorAll('button, a[href], input, select, textarea, [role=button], [onclick]')) {
    const r = el.getBoundingClientRect();
    if (r.width < 1 || r.height < 1) continue;
    const cx = r.x + r.width / 2, cy = r.y + r.height / 2;
    if (cx < 0 || cy < 0 || cx > vw || cy > vh) continue;
    checked++;
    if (el.disabled) { if (disabled.length < 5) disabled.push({ element: desc(el), label: label(el) }); continue; }
    const top = document.elementFromPoint(cx, cy);
    if (!top || top === el || el.contains(top) || top.contains(el)) continue;
    if (covered.length < 10) covered.push({ element: desc(el), label: label(el), covered_by: desc(top), ...styleOf(top) });
  }

  const overlays = [];
  if (vw > 0 && vh > 0) {
    for (const el of document.body ? document.body.querySelectorAll('*') : []) {
      const cs = getComputedStyle(el);
      if ((cs.position !== 'fixed' && cs.position !== 'absolute') || cs.display === 'none' || cs.visibility === 'hidden') continue;
      const r = el.getBoundingClientRect();
      const area = Math.max(0, Math.min(r.right, vw) - Math.max(r.left, 0)) * Math.max(0, Math.min(r.bottom, vh) - Math.max(r.top, 0));
      if (area / (vw * vh) < 0.5) continue;
      if (overlays.length < 5) overlays.push({ element: desc(el), cover_percent: Math.round(100 * area / (vw * vh)), ...styleOf(el) });
    }
  }

  const canvases = [];
  for (const c of [...document.querySelectorAll('canvas')].slice(0, 4)) {
    const info = { element: desc(c), size: c.width + 'x' + c.height, readable: false };
    if (c.width < 1 || c.height < 1) { info.note = 'canvas has zero size'; canvases.push(info); continue; }
    let ctx = null;
    try { ctx = c.getContext('2d'); } catch (e) {}
    if (!ctx) { info.note = 'not a 2D canvas (WebGL or other): pixels not sampled'; canvases.push(info); continue; }
    try {
      // one read for normal canvases; per-sample reads for huge ones (a 4K
      // retina sketch would otherwise allocate ~130 MB on every open/reload)
      const whole = c.width * c.height <= 4000000 ? ctx.getImageData(0, 0, c.width, c.height).data : null;
      const counts = new Map(), N = 32;
      for (let j = 0; j < N; j++) for (let i = 0; i < N; i++) {
        const x = Math.min(c.width - 1, Math.floor((i + 0.5) * c.width / N));
        const y = Math.min(c.height - 1, Math.floor((j + 0.5) * c.height / N));
        let r, g, b, a;
        if (whole) {
          const off = (y * c.width + x) * 4;
          r = whole[off]; g = whole[off + 1]; b = whole[off + 2]; a = whole[off + 3];
        } else {
          [r, g, b, a] = ctx.getImageData(x, y, 1, 1).data;
        }
        const key = (r >> 4) + ',' + (g >> 4) + ',' + (b >> 4) + ',' + (a >> 6);
        const hex = a < 8 ? 'transparent' : '#' + [r, g, b].map((v) => v.toString(16).padStart(2, '0')).join('');
        const e = counts.get(key) || { hex, n: 0 };
        e.n++; counts.set(key, e);
      }
      // group shades into 4-bit-per-channel buckets
      const all = [...counts.values()].sort((a, b) => b.n - a.n);
      const top = all.slice(0, 6).filter((e) => e.n / (N * N) >= 0.01);
      info.readable = true;
      info.distinct = all.length;
      info.colors = top.map((e) => ({ hex: e.hex, percent: Math.max(1, Math.round(100 * e.n / (N * N))) }));
      info.uniform = all[0].n >= 0.98 * N * N;
    } catch (e) { info.note = 'pixels not readable (' + e.name + ')'; }
    canvases.push(info);
  }
  return JSON.stringify({ viewport: vw + 'x' + vh, interactive_checked: checked, covered, disabled, overlays, canvases });
})()`

func styleText(s ProbeStyle) string {
	parts := []string{"position " + s.Position}
	if s.ZIndex != "auto" && s.ZIndex != "" {
		parts = append(parts, "z-index "+s.ZIndex)
	}
	parts = append(parts, s.Size, "pointer-events "+s.PointerEvents)
	if s.Opacity != "1" && s.Opacity != "" {
		parts = append(parts, "opacity "+s.Opacity)
	}
	if s.Empty {
		parts = append(parts, "empty")
	}
	return strings.Join(parts, ", ")
}

func quoted(label string) string {
	if label == "" {
		return ""
	}
	return fmt.Sprintf(" %q", label)
}

// findings turns the probe into short sentences, most specific first.
func (p *ProbeResult) findings() []string {
	var out []string
	coveredBy := map[string]bool{}
	for _, c := range p.Covered {
		coveredBy[c.CoveredBy] = true
		out = append(out, fmt.Sprintf("%s%s is covered by %s (%s): a click at its centre lands on that element instead",
			c.Element, quoted(c.Label), c.CoveredBy, styleText(c.ProbeStyle)))
	}
	for _, o := range p.Overlays {
		if coveredBy[o.Element] {
			continue
		}
		if o.PointerEvents == "none" && (o.Empty || o.Opacity == "0") {
			continue // invisible and click-through: harmless
		}
		out = append(out, fmt.Sprintf("%s covers %d%% of the viewport (%s)", o.Element, o.CoverPercent, styleText(o.ProbeStyle)))
	}
	for _, d := range p.Disabled {
		out = append(out, fmt.Sprintf("%s%s is disabled", d.Element, quoted(d.Label)))
	}
	for _, c := range p.Canvases {
		switch {
		case !c.Readable:
			out = append(out, fmt.Sprintf("canvas %s %s: %s", c.Element, c.Size, c.Note))
		case c.Uniform && len(c.Colors) > 0:
			out = append(out, fmt.Sprintf("canvas %s %s shows a single colour %s in all sampled pixels: nothing visible is drawn on top of it, or an opaque layer covers what was drawn",
				c.Element, c.Size, c.Colors[0].Hex))
		default:
			cs := make([]string, 0, len(c.Colors))
			for _, col := range c.Colors {
				cs = append(cs, fmt.Sprintf("%s %d%%", col.Hex, col.Percent))
			}
			out = append(out, fmt.Sprintf("canvas %s %s: %d distinct colours in 32x32 samples, most common %s", c.Element, c.Size, c.Distinct, strings.Join(cs, ", ")))
		}
	}
	return out
}

// Problems keeps only findings that point at something wrong (for open/reload).
func (p *ProbeResult) problems() []string {
	q := *p
	var canv []ProbeCanvas
	for _, c := range p.Canvases {
		if c.Uniform {
			canv = append(canv, c)
		}
	}
	q.Canvases = canv
	return q.findings()
}

func parseProbe(v any) (*ProbeResult, error) {
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("probe returned %T", v)
	}
	var p ProbeResult
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return nil, fmt.Errorf("parse probe: %w", err)
	}
	p.Findings = p.findings()
	return &p, nil
}

func (s *BridgeServer) probe(ctx context.Context, contextID string) (*ProbeResult, error) {
	if err := s.guard(ctx, contextID); err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := s.bidi.Evaluate(cctx, contextID, probeJS, true)
	if err != nil {
		return nil, explainBiDiError(err)
	}
	if !res.OK {
		msg := "probe script failed"
		if res.Exception != nil {
			msg += ": " + res.Exception.Text
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return parseProbe(res.Value)
}
