package output

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"
)

func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func WriteError(out, errOut io.Writer, asJSON bool, err error) {
	if err == nil {
		return
	}
	if asJSON {
		_ = WriteJSON(out, map[string]string{"error": err.Error()})
		return
	}
	_, _ = fmt.Fprintf(errOut, "error: %v\n", err)
}

func NewTabWriter(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
}
