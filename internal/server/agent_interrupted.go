package server

import (
	"context"
	"time"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/restgateway"
	"ur-backupos/internal/state"
)

// Interrupted computer backups of the appliance plans
// (docs/architecture/2026-12-27-agent-interrupted-backup.md). A computer
// reaches its repository only through this server. Once the server lets nothing
// of an execution through any more, that execution is over for the repository,
// whatever the computer does.

// admit is the repository gate: only the execution this server run handed out,
// still renews and gave its key to may use the repository, and only for the
// computer and repository it is bound to. After a restart no old execution is
// known, so all of them are shut out.
func (s *agentDispatchService) admit(agent string, b restgateway.Binding, execution string) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.renew[execution]
	if s.closed || r == nil || r.stopped || r.closed || r.grant != grantDelivered || s.held != nil && s.held(r.claim.PolicyID) {
		return nil, false
	}
	binding, ok := s.policies[r.claim.PolicyID]
	if !ok || binding.AgentID() != agent || binding.SourceID() != b.SourceID || binding.RepositoryID() != b.RepositoryID {
		return nil, false
	}
	if s.requests == nil {
		s.requests = map[string]int{}
	}
	s.requests[execution]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.requests[execution]--; s.requests[execution] == 0 {
			delete(s.requests, execution)
		}
	}, true
}

// closeAccess closes the repository to an execution that reported its end and
// reports whether none of its requests is still running.
func (s *agentDispatchService) closeAccess(execution string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.renew[execution]; r != nil {
		r.closed = true
	}
	return s.requests[execution] == 0
}

// limitReached notes that the storage refused data of the running backup of a
// plan because the limit of the computer is reached. Trying again is useless
// until the limit is raised, so the job ends with this cause.
func (s *agentDispatchService) limitReached(policy string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for execution, r := range s.renew {
		if r.claim.PolicyID == policy && r.grant == grantDelivered {
			if s.full == nil {
				s.full = map[string]bool{}
			}
			s.full[execution] = true
		}
	}
}

func (s *agentDispatchService) isFull(execution string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.full[execution]
}

// shutOut closes the repository to one execution for good and reports whether
// none of its requests is still running. The claim is no longer renewed.
func (s *agentDispatchService) shutOut(execution string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.renew[execution]; r != nil {
		r.stopped = true
		r.cancel()
	}
	return s.requests[execution] == 0
}

// asksAgain notes that a computer requests a key it already received. It has
// lost the run, for example because it was switched off and on again; a healthy
// one asks once.
func (s *agentDispatchService) asksAgain(agent string, request agentwire.GrantRequest) {
	if s == nil || !s.interrupts {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.renew[request.ExecutionID]
	if r == nil || r.claim.ID != request.JobID || r.grant != grantDelivered {
		return
	}
	if binding, ok := s.policies[r.claim.PolicyID]; ok && binding.AgentID() == agent {
		r.stopped = true
		r.cancel()
	}
}

// interrupted reports whether a held execution should not be renewed any more:
// the computer reported that it failed, or it has been silent for too long. A
// computer that reported the end may be switched off while its backup is checked.
func (s *agentDispatchService) interrupted(ctx context.Context, c state.Claim) bool {
	if !s.interrupts {
		return false
	}
	phase, err := s.store.AgentPhase(ctx, c, s.now().UTC())
	if err != nil {
		return false // the renewal itself decides about a lost claim
	}
	switch phase {
	case "ended":
		return false
	case "failed", "awaiting_reconciliation":
		return true
	}
	return !s.isPresent(c.PolicyID)
}

// settle decides an execution without a living renewal. It returns false when
// the execution stays open and has to be looked at again.
func (s *agentDispatchService) settle(ctx context.Context, c state.Claim) bool {
	if !s.shutOut(c.ExecutionID) {
		return false
	}
	at := s.now().UTC()
	phase, err := s.store.AgentPhase(ctx, c, at)
	if err != nil {
		return false
	}
	if phase == "ended" {
		// Keep the claim: the completion owner checks the backup under it.
		return true
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if s.store.ResolveAgentInterrupted(persist, c, at, false, s.isFull(c.ExecutionID)) != nil {
		return false
	}
	s.mu.Lock()
	delete(s.full, c.ExecutionID)
	s.mu.Unlock()
	return true
}
