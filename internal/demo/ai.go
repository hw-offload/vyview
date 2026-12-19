package demo

import (
	"context"

	"github.com/hw-offload/vyview/internal/aidiag"
)

type DiagnosticContextProvider interface {
	DiagnosticContext(context.Context) (aidiag.Snapshot, error)
}

type AIView struct {
	Shell
	CSRF string
}
