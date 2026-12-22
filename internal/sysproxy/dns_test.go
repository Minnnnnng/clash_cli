package sysproxy

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type fakeDNSRunner struct {
	getOutputs map[string]string
	calls      [][]string
}

func (f *fakeDNSRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	call := append([]string{name}, args...)
	f.calls = append(f.calls, call)
	if name == "networksetup" && len(args) >= 2 && args[0] == "-getdnsservers" {
		return []byte(f.getOutputs[args[1]]), nil
	}
	return nil, nil
}

func TestCaptureAndRestoreDNS(t *testing.T) {
	backupPath := filepath.Join(t.TempDir(), "dns-backup.json")
	runner := &fakeDNSRunner{
		getOutputs: map[string]string{
			"Wi-Fi":    "1.1.1.1\n8.8.8.8\n",
			"Ethernet": "There aren't any DNS Servers set on Ethernet.\n",
		},
	}

	snap, err := CaptureDNS(context.Background(), runner, []string{"Wi-Fi", "Ethernet"}, backupPath)
	if err != nil {
		t.Fatalf("CaptureDNS: %v", err)
	}
	if !slices.Equal(snap.Services["Wi-Fi"], []string{"1.1.1.1", "8.8.8.8"}) {
		t.Fatalf("unexpected Wi-Fi DNS: %v", snap.Services["Wi-Fi"])
	}
	if len(snap.Services["Ethernet"]) != 0 {
		t.Fatalf("expected empty Ethernet DNS, got %v", snap.Services["Ethernet"])
	}

	// Second capture should preserve the original snapshot instead of overwriting.
	runner.getOutputs["Wi-Fi"] = "198.18.0.2\n"
	snap2, err := CaptureDNS(context.Background(), runner, []string{"Wi-Fi"}, backupPath)
	if err != nil {
		t.Fatalf("second CaptureDNS: %v", err)
	}
	if !slices.Equal(snap2.Services["Wi-Fi"], []string{"1.1.1.1", "8.8.8.8"}) {
		t.Fatalf("expected original snapshot preserved, got %v", snap2.Services["Wi-Fi"])
	}

	restored, err := RestoreDNS(context.Background(), runner, backupPath)
	if err != nil {
		t.Fatalf("RestoreDNS: %v", err)
	}
	if !slices.Equal(restored, []string{"Ethernet", "Wi-Fi"}) {
		t.Fatalf("unexpected restored services: %v", restored)
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("expected backup file removed after restore, stat err=%v", err)
	}

	// Verify exact setdnsservers invocations.
	var sawEthernetEmpty, sawWiFi bool
	for _, c := range runner.calls {
		if slices.Equal(c, []string{"networksetup", "-setdnsservers", "Ethernet", "Empty"}) {
			sawEthernetEmpty = true
		}
		if slices.Equal(c, []string{"networksetup", "-setdnsservers", "Wi-Fi", "1.1.1.1", "8.8.8.8"}) {
			sawWiFi = true
		}
	}
	if !sawEthernetEmpty || !sawWiFi {
		t.Fatalf("expected both restore calls, got %+v", runner.calls)
	}
}
