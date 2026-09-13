package safelog

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestRecoveryDoesNotFormatPayload(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	func() { defer Recover(logger, "test"); panic("token address password secret") }()
	text := output.String()
	if strings.Contains(text, "password") || strings.Contains(text, "token") {
		t.Fatal("payload leaked")
	}
	for _, want := range []string{"panic recovered", "component", "error_type", "string"} {
		if !strings.Contains(text, want) {
			t.Fatal("missing safe diagnostic")
		}
	}
}
