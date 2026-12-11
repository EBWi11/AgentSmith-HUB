package project

import (
	"errors"
	"testing"

	"AgentSmith-HUB/common"
)

func TestRestartReportsConflictWhenAnotherRestartIsInFlight(t *testing.T) {
	p := &Project{Id: "restart-conflict", Status: common.StatusStopping, Testing: true}
	p.restartMu.Lock()
	defer p.restartMu.Unlock()

	if err := p.Restart(true, "api"); !errors.Is(err, ErrRestartInProgress) {
		t.Fatalf("overlapping restart returned %v, want %v", err, ErrRestartInProgress)
	}
	if got := p.GetStatus(); got != common.StatusStopping {
		t.Fatalf("overlapping restart changed project status to %s", got)
	}
}
