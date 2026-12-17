package browser

import (
	"strings"
	"testing"
)

// shapes taken from Chrome on the click-overlay and canvas-layers scenarios
const probeBug = `{"viewport":"1280x900","interactive_checked":4,
 "covered":[{"element":"button#save.btn.btn-primary","label":"Save","covered_by":"div#toasts.toast-layer","position":"fixed","z_index":"20","pointer_events":"auto","opacity":"1","size":"1280x900","empty":true}],
 "disabled":[],
 "overlays":[{"element":"div#toasts.toast-layer","cover_percent":100,"position":"fixed","z_index":"20","pointer_events":"auto","opacity":"1","size":"1280x900","empty":true}],
 "canvases":[{"element":"canvas#sketch","size":"600x600","readable":true,"distinct":1,"colors":[{"hex":"#141821","percent":100}],"uniform":true}]}`

const probeFixed = `{"viewport":"1280x900","interactive_checked":4,"covered":[],"disabled":[],
 "overlays":[{"element":"div#toasts.toast-layer","cover_percent":100,"position":"fixed","z_index":"20","pointer_events":"none","opacity":"1","size":"1280x900","empty":true}],
 "canvases":[{"element":"canvas#sketch","size":"600x600","readable":true,"distinct":50,"colors":[{"hex":"#101319","percent":23},{"hex":"#d47822","percent":2}],"uniform":false}]}`

func TestProbeFindings(t *testing.T) {
	p, err := parseProbe(probeBug)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Findings) != 2 {
		t.Fatalf("want covered button + flat canvas (overlay already named as the cover), got %q", p.Findings)
	}
	if !strings.Contains(p.Findings[0], `button#save.btn.btn-primary "Save" is covered by div#toasts.toast-layer (position fixed, z-index 20, 1280x900, pointer-events auto, empty)`) {
		t.Fatalf("covered finding: %q", p.Findings[0])
	}
	if !strings.Contains(p.Findings[1], "single colour #141821") {
		t.Fatalf("canvas finding: %q", p.Findings[1])
	}
	if len(p.problems()) != 2 {
		t.Fatalf("both are problems: %q", p.problems())
	}

	f, err := parseProbe(probeFixed)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Findings) != 1 || !strings.Contains(f.Findings[0], "50 distinct colours") {
		t.Fatalf("fixed page: only the canvas summary, got %q", f.Findings)
	}
	if len(f.problems()) != 0 {
		t.Fatalf("fixed page has no problems, got %q", f.problems())
	}

	// Uniform canvas with empty colors must not panic
	emptyUniform := `{"viewport":"0x0","interactive_checked":0,"canvases":[{"element":"canvas#c","size":"10x10","readable":true,"uniform":true,"colors":[]}]}`
	if _, err := parseProbe(emptyUniform); err != nil {
		t.Fatalf("empty uniform colors should not fail/panic: %v", err)
	}
}
