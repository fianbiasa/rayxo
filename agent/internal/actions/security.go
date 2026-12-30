package actions

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"rayxo/agent/internal/clamav"
	"rayxo/agent/internal/crowdsec"
	"rayxo/agent/internal/lynis"
	"rayxo/agent/internal/malware"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/security"
)

// The reasons the panel explains when a security tool refuses something.
const (
	reasonChanged  = "changed"
	reasonNotFound = "not_found"
)

// securityJobs turns on the tools that have to be installed. security.Jobs
// implements it.
type securityJobs interface {
	Start(ctx context.Context, tool string) error
	Status(ctx context.Context) (*security.State, error)
}

// sharedBlocklist is CrowdSec. crowdsec.Manager implements it.
type sharedBlocklist interface {
	Status(ctx context.Context) (crowdsec.Status, error)
	Disable(ctx context.Context) error
	Unblock(ctx context.Context, address string) error
	Refresh(ctx context.Context) error
}

// securityAudit is Lynis. lynis.Manager implements it.
type securityAudit interface {
	Status(ctx context.Context) (lynis.Status, error)
	Start(ctx context.Context) error
	Disable(ctx context.Context) error
}

// malwareCheck is the check with Maldet's signatures. malware.Manager
// implements it.
type malwareCheck interface {
	Status(ctx context.Context) (malware.Status, error)
	Enable(ctx context.Context) error
	Disable(ctx context.Context) error
	Start(ctx context.Context) error
	StartChanged(ctx context.Context) error
	Quarantine(id string) error
	Ignore(id string) error
}

// newMalwareCheck returns the server's malware check, which shares the
// quarantine of ClamAV.
func newMalwareCheck() *malware.Manager {
	quarantine := clamav.New(clamav.DefaultConfig())

	return malware.New(malware.DefaultConfig(func(path, signature, sum string, size int64) error {
		return quarantine.QuarantineFile(path, signature, clamav.SourceMalwareCheck, &clamav.Content{SHA256: sum, Size: size})
	}))
}

// RefreshSecurityTools brings the units and settings of the security tools
// that are on up to this agent's. They are otherwise only written when an
// administrator turns a tool on.
func RefreshSecurityTools(ctx context.Context) error {
	return errors.Join(
		security.NewCrowdSec().Refresh(ctx),
		security.NewLynis().RefreshUnits(ctx),
		newMalwareCheck().RefreshUnits(ctx),
	)
}

type securityStartParams struct {
	Tool string `json:"tool"`
}

// securityJobMethods returns the methods that turn a tool on.
func securityJobMethods(jobs securityJobs) map[string]rpc.Method {
	return map[string]rpc.Method{
		// The job under way or the last one; job is null without any.
		"security.job": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
				return nil, err
			}

			state, err := jobs.Status(ctx)
			if err != nil {
				return nil, err
			}

			return map[string]*security.State{"job": state}, nil
		}},
		"security.start": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params securityStartParams
			if err := rpc.DecodeParams(raw, &params); err != nil {
				return nil, err
			}

			if !security.Valid(params.Tool) {
				return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: no security tool %q", params.Tool)
			}

			if err := jobs.Start(ctx, params.Tool); err != nil {
				if errors.Is(err, security.ErrRunning) {
					return nil, refusal(reasonBusy, "a security tool is already being turned on")
				}

				return nil, err
			}

			return params, nil
		}},
	}
}

// crowdsecMethods returns the crowdsec.* methods. Lifting a block is part of
// bfm.unban and the addresses that are never blocked are part of
// bfm.whitelist (see bruteForceMethods).
func crowdsecMethods(server sharedBlocklist) map[string]rpc.Method {
	return map[string]rpc.Method{
		"crowdsec.status": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
				return nil, err
			}

			status, err := server.Status(ctx)
			if err != nil {
				return nil, systemError(err)
			}

			return status, nil
		}},
		"crowdsec.disable": simple("crowdsec", server.Disable),
	}
}

// bruteForceMethods returns the bfm.* methods with CrowdSec taking part: an
// address that is unblocked or put on the whitelist is so for both.
func bruteForceMethods(monitor bruteForceMonitor, server sharedBlocklist) map[string]rpc.Method {
	methods := bfmMethods(monitor)

	unban := methods["bfm.unban"]
	handleUnban := unban.Handler
	unban.Handler = func(ctx context.Context, raw json.RawMessage) (any, error) {
		result, err := handleUnban(ctx, raw)
		if err != nil {
			return nil, err
		}

		var params bfmUnbanParams
		if err := rpc.DecodeParams(raw, &params); err != nil {
			return nil, err
		}

		if err := server.Unblock(ctx, params.IP); err != nil {
			return nil, systemError(err)
		}

		return result, nil
	}
	methods["bfm.unban"] = unban

	whitelist := methods["bfm.whitelist"]
	handleWhitelist := whitelist.Handler
	whitelist.Handler = func(ctx context.Context, raw json.RawMessage) (any, error) {
		result, err := handleWhitelist(ctx, raw)
		if err != nil {
			return nil, err
		}

		if err := server.Refresh(ctx); err != nil {
			return nil, systemError(err)
		}

		return result, nil
	}
	methods["bfm.whitelist"] = whitelist

	return methods
}

// lynisMethods returns the lynis.* methods.
func lynisMethods(audit securityAudit) map[string]rpc.Method {
	return map[string]rpc.Method{
		"lynis.status": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
				return nil, err
			}

			status, err := audit.Status(ctx)
			if err != nil {
				return nil, systemError(err)
			}

			return status, nil
		}},
		"lynis.run":     simple("lynis", audit.Start),
		"lynis.disable": simple("lynis", audit.Disable),
	}
}

// malwareScanParams are the params of malware.scan.
type malwareScanParams struct {
	// Changed: only look at the files that are new or changed since the last
	// check, and only while the nightly check is on.
	Changed bool `json:"changed"`
}

type malwareFindingParams struct {
	ID string `json:"id"`
}

// malwareMethods returns the malware.* methods.
func malwareMethods(check malwareCheck) map[string]rpc.Method {
	finding := func(change func(id string) error) rpc.Method {
		return rpc.Method{
			Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
				var params malwareFindingParams
				if err := rpc.DecodeParams(raw, &params); err != nil {
					return nil, err
				}

				if err := change(params.ID); err != nil {
					return nil, malwareError(err)
				}

				return struct{}{}, nil
			},
			LockKey: func(json.RawMessage) (string, error) { return "malware", nil },
		}
	}

	enable := simple("malware", check.Enable)
	// It fetches some 7 MB of signatures, trying again when that fails.
	enable.Timeout = 10 * time.Minute

	return map[string]rpc.Method{
		"malware.status": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
				return nil, err
			}

			status, err := check.Status(ctx)
			if err != nil {
				return nil, systemError(err)
			}

			return status, nil
		}},
		"malware.enable":  enable,
		"malware.disable": simple("malware", check.Disable),
		"malware.scan": {
			Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var params malwareScanParams
				if err := rpc.DecodeParams(raw, &params); err != nil {
					return nil, err
				}

				start := check.Start
				if params.Changed {
					start = check.StartChanged
				}

				if err := start(ctx); err != nil {
					return nil, systemError(err)
				}

				return struct{}{}, nil
			},
			LockKey: func(json.RawMessage) (string, error) { return "malware", nil },
		},
		"malware.quarantine": finding(check.Quarantine),
		"malware.ignore":     finding(check.Ignore),
	}
}

// malwareError is why a finding could not be handled, with the reason the
// panel explains.
func malwareError(err error) error {
	switch {
	case errors.Is(err, malware.ErrNotFound), errors.Is(err, os.ErrNotExist):
		return refusal(reasonNotFound, "the file is no longer there")
	case errors.Is(err, clamav.ErrFileChanged):
		return refusal(reasonChanged, "the file has changed since it was found")
	}

	slog.Error("a file of the malware check could not be handled", "error", err)

	return systemError(err)
}

// simple is a method without parameters that does one thing and says nothing;
// those with the same key wait for each other.
func simple(key string, do func(ctx context.Context) error) rpc.Method {
	return rpc.Method{
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
				return nil, err
			}

			if err := do(ctx); err != nil {
				return nil, systemError(err)
			}

			return struct{}{}, nil
		},
		LockKey: func(json.RawMessage) (string, error) { return key, nil },
	}
}
