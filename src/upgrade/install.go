package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type Installation struct {
	Root, Stage, Target, Previous, JobID string
}

func checkLayout(root, version string) error {
	if installedVersion(root) != version {
		return errors.New("installed VERSION changed")
	}
	for _, name := range []string{binary, "lib", "lib/librure.so", "VERSION", "web", "web/index.html"} {
		info, err := os.Lstat(filepath.Join(root, name))
		directory := name == "lib" || name == "web"
		if err != nil || !(directory && info.IsDir() || !directory && info.Mode().IsRegular()) {
			return fmt.Errorf("invalid install path %s", name)
		}
	}
	return nil
}

func (p Installation) backup() string { return filepath.Join(p.Stage, "previous") }

func (p Installation) swap() error {
	if err := checkLayout(p.Root, p.Previous); err != nil {
		return err
	}
	if err := checkLayout(p.Stage, p.Target); err != nil {
		return err
	}
	// The web client also accepts a deployment-specific runtime config.
	webConfig := filepath.Join(p.Root, "web/config.json")
	if st, err := os.Lstat(webConfig); err == nil {
		if !st.Mode().IsRegular() {
			return errors.New("web/config.json must be a regular file")
		}
		dest := filepath.Join(p.Stage, "web/config.json")
		if err = os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err = os.Link(webConfig, dest); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Join(p.backup(), "lib"), 0700); err != nil {
		return err
	}
	for _, name := range files {
		live := filepath.Join(p.Root, name)
		if err := os.Rename(live, filepath.Join(p.backup(), name)); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(p.Stage, name), live); err != nil {
			return err
		}
	}
	return nil
}

// Only paths already moved to previous/ are eligible for rollback. Keeping
// each on the same filesystem makes a partial swap recoverable too.
func (p Installation) restore() error {
	var result error
	for i := len(files) - 1; i >= 0; i-- {
		name := files[i]
		prev := filepath.Join(p.backup(), name)
		live := filepath.Join(p.Root, name)
		if _, err := os.Stat(prev); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if exists(live) {
			if err := os.Rename(live, filepath.Join(p.Stage, name)); err != nil {
				result = errors.Join(result, err)
				continue
			}
		}
		result = errors.Join(result, os.Rename(prev, live))
	}
	return result
}

func (p Installation) rollback(reason error) error {
	err := p.restore()
	event, _ := json.Marshal(map[string]any{"timestamp": time.Now(), "type": "upgrade", "job_id": p.JobID, "error": reason.Error(), "restored": err == nil})
	_ = appendLog(p.Root, event)
	if err != nil {
		return fmt.Errorf("restore failed, backup retained in %s: %w", p.backup(), err)
	}
	os.RemoveAll(p.Stage)
	return syscall.Exec(filepath.Join(p.Root, binary), os.Args, os.Environ())
}

// Replace runs only after graceful shutdown. Re-exec keeps the process ID,
// command line, working directory and service environment on the happy path.
func (m *Manager) Replace(p Installation, drained bool) error {
	if !drained {
		return p.rollback(errors.New("shutdown incomplete: check HUB drain logs for pending work or output failures"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	j, err := m.job(ctx)
	if err != nil || j == nil || j.ID != p.JobID || j.Status != "running" || j.Index < 0 || j.node() != m.Self.ID || j.Deadline < time.Now().Add(100*time.Second).Unix() {
		return p.rollback(errors.New("upgrade job unavailable, changed or expired"))
	}
	if err = p.swap(); err != nil {
		return p.rollback(err)
	}
	if err = p.launchGuard(); err != nil {
		return p.rollback(err)
	}
	return nil
}

const guardEnv = "HUB_INTERNAL_UPGRADE_GUARD"
const readyEnv = "HUB_INTERNAL_UPGRADE_FD"

// Start can succeed before the Linux loader discovers a missing shared
// library. Require the watchdog itself to acknowledge startup before exec.
func startGuard(guard *exec.Cmd) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	guard.ExtraFiles = []*os.File{w} // descriptor 3 in the watchdog
	err = guard.Start()
	w.Close()
	if err != nil {
		return err
	}
	var ack [1]byte
	if err = r.SetReadDeadline(time.Now().Add(10 * time.Second)); err == nil {
		_, err = io.ReadFull(r, ack[:])
	}
	if err != nil || ack[0] != 1 {
		_ = guard.Process.Kill()
		_ = guard.Wait()
		return errors.New("upgrade watchdog failed to start")
	}
	return nil
}

// Launch the previous, known-good executable as a short-lived watchdog.
// A private pipe survives exec and is acknowledged only after API startup.
func (p Installation) launchGuard() error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	guard := exec.Command(filepath.Join(p.backup(), binary), os.Args[1:]...)
	guard.Stdin, guard.Stdout, guard.Stderr = r, os.Stdout, os.Stderr
	guard.Env = append(os.Environ(), guardEnv+"="+strconv.Itoa(os.Getpid())+","+p.JobID, "LD_LIBRARY_PATH="+filepath.Join(p.backup(), "lib")+":"+os.Getenv("LD_LIBRARY_PATH"))
	if err = startGuard(guard); err != nil {
		return err
	}
	// Only the re-exec'd HUB may inherit the writer. If the guard kept a copy
	// it would never observe EOF when the candidate exited early.
	if _, err = unix.FcntlInt(w.Fd(), unix.F_SETFD, 0); err == nil {
		env := append(os.Environ(), readyEnv+"="+strconv.Itoa(int(w.Fd()))+","+strconv.Itoa(guard.Process.Pid))
		err = syscall.Exec(filepath.Join(p.Root, binary), os.Args, env)
	}
	// An exec failure leaves this process alive. Disarm the guard before
	// restoring in-process so there cannot be two rollback attempts.
	_, _ = w.Write([]byte{2})
	_ = guard.Wait()
	return err
}

// Bootstrap is called before flags or cluster initialization.
func Bootstrap() func() {
	if parentID, jobID, ok := strings.Cut(os.Getenv(guardEnv), ","); ok {
		parent, e := strconv.Atoi(parentID)
		if e != nil || parent <= 1 {
			panic("invalid upgrade parent")
		}
		os.Unsetenv(guardEnv)
		exe, err := os.Executable()
		if err != nil {
			panic(err)
		}
		backup := filepath.Dir(exe)
		stage := filepath.Dir(backup)
		if filepath.Base(backup) != "previous" || !strings.HasPrefix(filepath.Base(stage), ".hub-upgrade-") {
			panic("invalid watchdog layout")
		}
		os.Setenv("LD_LIBRARY_PATH", strings.TrimPrefix(os.Getenv("LD_LIBRARY_PATH"), filepath.Join(backup, "lib")+":"))
		p := Installation{Root: filepath.Dir(stage), Stage: stage, JobID: jobID}
		if err = p.guard(parent); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	fdStr, pidStr, ok := strings.Cut(os.Getenv(readyEnv), ",")
	if !ok {
		return func() {}
	}
	os.Unsetenv(readyEnv)
	fd, err := strconv.Atoi(fdStr)
	pid, e := strconv.Atoi(pidStr)
	if err != nil || e != nil || fd < 3 || pid <= 1 {
		panic("invalid upgrade pipe")
	}
	syscall.CloseOnExec(fd)
	pipe := os.NewFile(uintptr(fd), "upgrade-ready")
	return func() {
		_, _ = pipe.Write([]byte{1})
		pipe.Close()
		if child, err := os.FindProcess(pid); err == nil {
			go child.Wait()
		}
	}
}

func (p Installation) guard(parent int) error {
	proc, err := os.FindProcess(parent)
	if err != nil {
		return err
	}
	defer proc.Release()
	ack := os.NewFile(3, "watchdog-ready")
	_, err = ack.Write([]byte{1})
	ack.Close()
	if err != nil {
		return err
	}
	ready := make(chan byte, 1)
	go func() {
		var b [1]byte
		_, _ = io.ReadFull(os.Stdin, b[:])
		ready <- b[0]
	}()
	select {
	case code := <-ready:
		if code == 2 {
			return nil
		}
		if code == 1 {
			return os.RemoveAll(p.Stage)
		}
	case <-time.After(90 * time.Second):
		if parent > 1 && os.Getppid() == parent {
			if err := proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				return err
			}
			// Give the kernel time to release the old listener and file locks.
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				return errors.New("timed out waiting for candidate exit")
			}
		}
	}
	return p.rollback(errors.New("new process exited or failed to start its API within 90s"))
}
