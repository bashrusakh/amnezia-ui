package server

import (
	"context"
	"errors"
	"fmt"

	"amnezia-ui/internal/awg"
)

// InterfaceAction selects the interface lifecycle mutation: stop or start of
// awg0 from the server state card. Both go through the official awg-quick
// mechanisms (Runtime.InterfaceDown/InterfaceUp) like the controlled restart,
// without the firewall part of start.sh (the 8 iptables rules are never
// duplicated, docs/templates-contract.md §12.3).
type InterfaceAction int

const (
	// InterfaceStop takes awg0 down: the VPN stops accepting connections while
	// the panel keeps serving; client records are not touched.
	InterfaceStop InterfaceAction = iota
	// InterfaceStart brings awg0 back up from awg0.conf.
	InterfaceStart
)

// ErrInterfaceStateUnknown refuses a lifecycle action when the interface probe
// did not establish presence or absence: an unavailable poll is not evidence
// of either state (§3.4), so no action is performed.
var ErrInterfaceStateUnknown = errors.New("server: interface state unknown")

// SetInterface stops or starts awg0 under the shared config lock (confMu):
// the same lock serializes restarts and config writes of the clients/server
// domains, so a lifecycle action cannot interleave with an applied restart.
//
// The probe decides the action: a confirmed present interface can be stopped,
// a confirmed absent one started; an already reached target state is a no-op.
// A failed awg-quick command is the known operational class ErrMutationFailed
// (event server_apply_failed) and is surfaced on the card by the HTTP layer.
func (s *Service) SetInterface(ctx context.Context, action InterfaceAction) error {
	s.confMu.Lock()
	defer s.confMu.Unlock()

	present, err := s.interfacePresent(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInterfaceStateUnknown, err)
	}
	switch action {
	case InterfaceStop:
		if !present {
			return nil // already stopped
		}
		if err := s.rt.InterfaceDown(ctx); err != nil {
			return s.fail("interface_stop", err)
		}
	case InterfaceStart:
		if present {
			return nil // already running
		}
		if err := s.rt.InterfaceUp(ctx); err != nil {
			return s.fail("interface_start", err)
		}
	default:
		return fmt.Errorf("server: unknown interface action %d", action)
	}
	return nil
}

// interfacePresent probes awg0 under the caller-held lock: the canonical
// iproute2 absence text is a confirmed absence (ErrInterfaceAbsent), any other
// failure stays unknown and is returned as an error.
func (s *Service) interfacePresent(ctx context.Context) (bool, error) {
	_, err := s.rt.LinkState(ctx)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, awg.ErrInterfaceAbsent):
		return false, nil
	default:
		return false, err
	}
}
