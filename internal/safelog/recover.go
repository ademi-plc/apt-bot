// Package safelog defines panic boundaries that never format recovered payloads.
package safelog

import (
	"fmt"
	"log/slog"
)

func Recover(logger *slog.Logger, component string) {
	if v := recover(); v != nil {
		logger.Error("panic recovered", "component", component, "error_type", fmt.Sprintf("%T", v))
	}
}
