package actions

import (
	"context"
	"encoding/json"
	"time"

	"rayxo/agent/internal/journal"
	"rayxo/agent/internal/mailtrace"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/srs"
)

// maxTraceDays bounds how far back a first mail.trace reads.
const maxTraceDays = 90

// srsSecretFile is the key setup.sh makes for the addresses of forwarded
// mail, in the server's hostname.
const srsSecretFile = "/etc/rayxo/srs.secret"

// srsRewriter returns what reads the addresses of forwarded mail.
func srsRewriter(server interface{ ServerHostname() (string, error) }) func() (*srs.Rewriter, error) {
	return func() (*srs.Rewriter, error) {
		hostname, err := server.ServerHostname()
		if err != nil {
			return nil, err
		}

		return srs.Load(srsSecretFile, hostname)
	}
}

// mailTracer is what mail.trace needs; *mailtrace.Tracer implements it.
type mailTracer interface {
	Read(ctx context.Context, cursor string, since time.Time) (mailtrace.Report, error)
}

type mailTraceParams struct {
	// Cursor is where the previous report stopped, as it returned it.
	Cursor string `json:"cursor"`
	// Days is how far back to start when there is no cursor yet.
	Days int `json:"days"`
}

// mailTraceMethods returns mail.trace: what became of email since the
// cursor the panel kept. It only reads, so it locks nothing.
func mailTraceMethods(tracer mailTracer) map[string]rpc.Method {
	return map[string]rpc.Method{
		"mail.trace": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params mailTraceParams
			if err := rpc.DecodeParams(raw, &params); err != nil {
				return nil, err
			}

			if err := journal.ValidateCursor(params.Cursor); err != nil {
				return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid cursor: %v", err)
			}

			if params.Days < 0 || params.Days > maxTraceDays {
				return nil, rpc.Errorf(rpc.CodeInvalidParams, "days must be 0 to %d", maxTraceDays)
			}

			report, err := tracer.Read(ctx, params.Cursor, time.Now().AddDate(0, 0, -params.Days))
			if err != nil {
				return nil, rpc.Errorf(rpc.CodeActionFailed, "the log of the mail server could not be read: %v", err)
			}

			return report, nil
		}},
	}
}
