package actions

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/software"
	"rayxo/agent/internal/webserver"
)

// The reasons a change of the server gives the panel when it did not start:
// something else is changing the server, or websites run on that PHP.
const (
	reasonBusy  = "busy"
	reasonInUse = "in_use"
)

// serverSoftware is the software of the server. software.Manager implements
// it.
type serverSoftware interface {
	Overview(ctx context.Context) (software.Overview, error)
	Start(ctx context.Context, change software.Change) error
	Status(ctx context.Context) (*software.State, error)
}

// softwareMethods returns the methods behind the panel's Software page.
func softwareMethods(server serverSoftware) map[string]rpc.Method {
	return map[string]rpc.Method{
		"software.status": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
				return nil, err
			}

			return server.Overview(ctx)
		}},
		// The change under way or the last one; job is null without any.
		"software.job": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
				return nil, err
			}

			state, err := server.Status(ctx)
			if err != nil {
				return nil, err
			}

			return map[string]*software.State{"job": state}, nil
		}},
		"software.start": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var change software.Change
			if err := rpc.DecodeParams(raw, &change); err != nil {
				return nil, err
			}

			if err := change.Validate(); err != nil {
				return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
			}

			if err := server.Start(ctx, change); err != nil {
				return nil, softwareError(err)
			}

			return change, nil
		}},
	}
}

// softwareError is why a change did not start, with the reason the panel
// explains. The accounts whose websites use a PHP version stay out of it.
func softwareError(err error) error {
	var inUse *webserver.PHPInUseError

	switch {
	case errors.Is(err, software.ErrRunning):
		return refusal(reasonBusy, "the server's software is already being changed")
	case errors.As(err, &inUse):
		return refusal(reasonInUse, "PHP "+inUse.Version+" still runs websites")
	}

	return err
}

func refusal(reason, message string) *rpc.Error {
	return &rpc.Error{Code: rpc.CodeActionFailed, Message: message, Data: map[string]string{"reason": reason}}
}

// backgroundWork is a change of the server that runs in a unit of its own.
type backgroundWork struct {
	name    string
	running func(ctx context.Context) bool
}

// serverChanges lets the methods that change the whole server, with setup.sh
// or apt, start only while no other such change runs, in the background or
// in a call.
type serverChanges struct {
	background []backgroundWork

	mu sync.Mutex
	// current is the method that is changing the server, if any.
	current string
}

// guard returns methods with those named refusing to start (reason busy)
// while another change of the server runs. They never wait for it: the
// administrator would have given up on the call by then.
func (s *serverChanges) guard(methods map[string]rpc.Method, names ...string) map[string]rpc.Method {
	for _, name := range names {
		method, ok := methods[name]
		if !ok {
			panic("actions: no method " + name + " to guard")
		}

		handler := method.Handler
		method.Handler = func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := s.begin(ctx, name); err != nil {
				return nil, err
			}
			defer s.end()

			return handler(ctx, raw)
		}

		methods[name] = method
	}

	return methods
}

func (s *serverChanges) begin(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.current != "" {
		return refusal(reasonBusy, "another change of the server is running; try again when it is done")
	}

	for _, work := range s.background {
		if work.running(ctx) {
			return refusal(reasonBusy, work.name+" is running; try again when it is done")
		}
	}

	s.current = name

	return nil
}

func (s *serverChanges) end() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.current = ""
}
