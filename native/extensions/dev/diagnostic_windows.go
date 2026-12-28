package dev

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const diagnosticMarker = "AI_ORG_DIAGNOSTIC_CHILD"

// RunDiagnostic is for the two fixed doctor steps in a private, per-request
// directory. Never expire or take over a reservation on the basis of age.
func RunDiagnostic(ctx context.Context, dir, step string, argv, environment []string, out io.Writer, timeout time.Duration) error {
	if step != "version" && step != "read" || len(argv) == 0 || !filepath.IsAbs(argv[0]) || !filepath.IsAbs(dir) || len(environment) == 0 || timeout <= 0 || os.Getenv(diagnosticMarker) != "" {
		return errors.New("invalid or recursive diagnostic")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, v := range environment {
		key, _, _ := strings.Cut(v, "=")
		if strings.EqualFold(key, diagnosticMarker) {
			return errors.New("recursive diagnostic")
		}
	}
	if err := os.Mkdir(filepath.Join(dir, ".reserved-"+step), 0700); err != nil {
		return errors.New("diagnostic step unavailable")
	}
	env := append(append([]string{}, environment...), diagnosticMarker+"=1")
	return runJob(ctx, dir, argv, out, timeout, environmentBlock(env), &quiet{processLimit: 16})
}
