package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"AgentSmith-HUB/common"
	"AgentSmith-HUB/project"

	"github.com/labstack/echo/v4"
)

// getProjects iterates GlobalProject under GlobalMu.RLock. Any accessor that
// re-acquires GlobalMu inside that callback deadlocks as soon as a writer is
// queued: the reader already holds the lock and waits for itself. Component
// writes happen constantly (start, stop, hot reload, cluster sync), so a
// dashboard poll can freeze the whole control plane.
func TestGetProjectsDoesNotDeadlockWithConcurrentWriters(t *testing.T) {
	const projectID = "list_deadlock_probe"
	project.SetProject(projectID, &project.Project{
		Id:     projectID,
		Status: common.StatusStopped,
		Config: &project.ProjectConfig{Id: projectID},
	})
	defer project.DeleteProject(projectID)
	defer project.DeleteProjectNew(projectID)

	e := echo.New()
	stop := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			project.SetProjectNew(projectID, "temporary")
			project.DeleteProjectNew(projectID)
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			req := httptest.NewRequest(http.MethodGet, "/projects", nil)
			rec := httptest.NewRecorder()
			if err := getProjects(e.NewContext(req, rec)); err != nil {
				t.Errorf("getProjects returned error: %v", err)
				return
			}
		}
	}()

	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		wg.Wait()
	}()

	select {
	case <-readerDone:
	case <-time.After(500 * time.Millisecond):
	}

	close(stop)
	select {
	case <-readerDone:
	case <-time.After(10 * time.Second):
		t.Fatal("getProjects deadlocked while a concurrent writer was waiting for GlobalMu")
	}
}

func TestSampleProfileWithConcurrentProjectLifecycle(t *testing.T) {
	p, err := project.NewProjectForTesting("content: |\n  INPUT.review -> RULESET.review\n  RULESET.review -> OUTPUT.review\n", "profile-race", func(kind, id string) (string, error) {
		switch kind {
		case "input":
			return "type: kafka\nkafka:\n  brokers: [127.0.0.1:1]\n  topic: review\n  group: review", nil
		case "ruleset":
			return "<root type=\"DETECTION\" name=\"Review\"><rule id=\"r\" name=\"r\"><check type=\"EQU\" field=\"event\">match</check></rule></root>", nil
		case "output":
			return "type: print", nil
		}
		return "", fmt.Errorf("unexpected %s", kind)
	})
	if err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	started := make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		for {
			select {
			case <-stop:
				return
			default:
				analyzeProjectProfile(p, "review")
			}
		}
	}()
	defer func() { close(stop); <-done }()
	<-started
	if err = p.StartForTesting(nil); err != nil {
		t.Fatal(err)
	}
	if err = p.StopForTesting(time.Second); err != nil {
		t.Fatal(err)
	}
}
