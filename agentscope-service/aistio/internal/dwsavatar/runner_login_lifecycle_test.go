package dwsavatar

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFakeDWS(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dws")
	script := `#!/bin/sh
trap 'exit 143' TERM
if [ "$1" = "auth" ] && [ "$2" = "login" ]; then
  echo "授权码: TESTCODE" >&2
  echo "请打开链接并已填入授权码:" >&2
  echo "https://example.invalid/device?code=PLACEHOLDER" >&2
  echo "将在 900 秒后过期" >&2
  while true; do sleep 1; done
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  echo '{"authenticated":false}'
  exit 0
fi
exit 0
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStartDeviceLoginSurvivesRequestContextCancel(t *testing.T) {
	bin := writeFakeDWS(t)
	runner := NewExecDWSRunner(bin)
	dirs, err := EnsureUserDirs(t.TempDir(), "owner-lifecycle")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	proc, err := runner.StartDeviceLogin(ctx, dirs, "")
	if err != nil {
		t.Fatal(err)
	}
	if proc == nil || proc.Cancel == nil {
		t.Fatal("expected login process")
	}
	defer proc.Cancel()

	cancel()
	time.Sleep(300 * time.Millisecond)

	select {
	case waitErr := <-proc.Done:
		t.Fatalf("login process exited after request context cancel: %v", waitErr)
	default:
	}

	proc.Cancel()
	select {
	case <-proc.Done:
	case <-time.After(3 * time.Second):
		t.Fatal("explicit Cancel did not stop login process")
	}
}

func TestManagerStopOwnerStillStopsDetachedLogin(t *testing.T) {
	bin := writeFakeDWS(t)
	mgr := NewManager(NewExecDWSRunner(bin), t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	info, err := mgr.StartDeviceLogin(ctx, "owner-stop", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.UserCode == "" {
		t.Fatal("expected parsed user code")
	}
	cancel()
	time.Sleep(200 * time.Millisecond)
	snap := mgr.GetLoginSession("owner-stop")
	if snap == nil || !snap.Active || snap.Status != "pending" {
		t.Fatalf("expected pending session after request cancel, got %+v", snap)
	}

	mgr.StopOwner("owner-stop")
	if got := mgr.GetLoginSession("owner-stop"); got != nil {
		t.Fatalf("StopOwner should drop login session, got %+v", got)
	}
}

func TestManagerReplaceAndCloseStopDetachedLogin(t *testing.T) {
	bin := writeFakeDWS(t)
	mgr := NewManager(NewExecDWSRunner(bin), t.TempDir())
	if _, err := mgr.StartDeviceLogin(context.Background(), "owner-replace", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.StartDeviceLogin(context.Background(), "owner-replace", "", nil); err != nil {
		t.Fatal(err)
	}
	snap := mgr.GetLoginSession("owner-replace")
	if snap == nil || !snap.Active {
		t.Fatalf("replacement should leave a pending session, got %+v", snap)
	}
	mgr.Close()
	if got := mgr.GetLoginSession("owner-replace"); got != nil {
		t.Fatalf("Close should drop login session, got %+v", got)
	}
}
