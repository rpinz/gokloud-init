package cloudinit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildPowerStateRequestInterpretsModeDelayAndTimeout(t *testing.T) {
	tests := []struct {
		name        string
		spec        powerStateSpec
		wantMode    string
		wantDelay   time.Duration
		wantTimeout time.Duration
	}{
		{
			name: "reboot-now-default-timeout",
			spec: powerStateSpec{
				Mode:  "reboot",
				Delay: "now",
			},
			wantMode:    "reboot",
			wantDelay:   0,
			wantTimeout: defaultPowerStateTimeout,
		},
		{
			name: "poweroff-seconds-delay-with-timeout",
			spec: powerStateSpec{
				Mode:    "poweroff",
				Delay:   "15",
				Timeout: intRef(5),
			},
			wantMode:    "poweroff",
			wantDelay:   15 * time.Second,
			wantTimeout: 5 * time.Second,
		},
		{
			name: "halt-minutes-delay-zero-timeout",
			spec: powerStateSpec{
				Mode:    "halt",
				Delay:   "+2",
				Timeout: intRef(0),
			},
			wantMode:    "halt",
			wantDelay:   2 * time.Minute,
			wantTimeout: 0,
		},
		{
			name: "delay-from-yaml-int-interface",
			spec: powerStateSpec{
				Mode:    "reboot",
				Delay:   7,
				Timeout: intRef(1),
			},
			wantMode:    "reboot",
			wantDelay:   7 * time.Second,
			wantTimeout: 1 * time.Second,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildPowerStateRequest(tc.spec)
			if err != nil {
				t.Fatalf("buildPowerStateRequest() error = %v", err)
			}
			if got.Mode != tc.wantMode || got.Delay != tc.wantDelay || got.Timeout != tc.wantTimeout {
				t.Fatalf("buildPowerStateRequest() = %#v, want mode=%q delay=%s timeout=%s", got, tc.wantMode, tc.wantDelay, tc.wantTimeout)
			}
		})
	}
}

func TestBuildPowerStateRequestRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name       string
		spec       powerStateSpec
		wantErrSub string
	}{
		{
			name:       "invalid-mode",
			spec:       powerStateSpec{Mode: "sleep", Delay: "now"},
			wantErrSub: "power_state_change.mode: unsupported value",
		},
		{
			name:       "negative-timeout",
			spec:       powerStateSpec{Mode: "reboot", Delay: "now", Timeout: intRef(-1)},
			wantErrSub: "power_state_change.timeout: must be >= 0",
		},
		{
			name:       "negative-delay-seconds",
			spec:       powerStateSpec{Mode: "reboot", Delay: "-1"},
			wantErrSub: "power_state_change.delay: must be >= 0",
		},
		{
			name:       "invalid-delay-format",
			spec:       powerStateSpec{Mode: "reboot", Delay: "+abc"},
			wantErrSub: "power_state_change.delay: unsupported value",
		},
		{
			name:       "fractional-delay-not-allowed",
			spec:       powerStateSpec{Mode: "reboot", Delay: 1.5},
			wantErrSub: "power_state_change.delay: unsupported value",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildPowerStateRequest(tc.spec)
			if err == nil {
				t.Fatalf("buildPowerStateRequest() error = nil, want %q", tc.wantErrSub)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("buildPowerStateRequest() error = %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestPowerStateHandlerSkipsAfterDoneMarker(t *testing.T) {
	root := t.TempDir()
	opts := Options{StateDir: filepath.Join(root, "state")}
	doc := cloudConfigDoc{PowerStateChange: &powerStateSpec{Mode: "reboot", Delay: "now"}}

	var calls int
	prevRunner := runPowerStateAction
	runPowerStateAction = func(req powerStateRequest) error {
		calls++
		return nil
	}
	t.Cleanup(func() {
		runPowerStateAction = prevRunner
	})

	first := &Result{}
	if err := (powerStateHandler{}).Apply(NewModuleContext(opts, doc, first)); err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("runner calls after first run = %d, want 1", calls)
	}
	if len(first.ModulesApplied) != 1 || first.ModulesApplied[0] != modulePowerState {
		t.Fatalf("first run ModulesApplied = %v, want [%s]", first.ModulesApplied, modulePowerState)
	}

	second := &Result{}
	if err := (powerStateHandler{}).Apply(NewModuleContext(opts, doc, second)); err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("runner calls after second run = %d, want still 1", calls)
	}
	if len(second.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", second.ModulesApplied)
	}
}

func TestPowerStateHandlerUsesDispatchMarkerForAntiRepeat(t *testing.T) {
	root := t.TempDir()
	opts := Options{StateDir: filepath.Join(root, "state")}
	doc := cloudConfigDoc{PowerStateChange: &powerStateSpec{Mode: "poweroff", Delay: "now"}}

	if err := markPowerStateDispatched(opts, powerStateRequest{Mode: "poweroff"}); err != nil {
		t.Fatalf("markPowerStateDispatched() error = %v", err)
	}
	var calls int
	prevRunner := runPowerStateAction
	runPowerStateAction = func(req powerStateRequest) error {
		calls++
		return nil
	}
	t.Cleanup(func() {
		runPowerStateAction = prevRunner
	})

	result := &Result{}
	if err := (powerStateHandler{}).Apply(NewModuleContext(opts, doc, result)); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("runner calls = %d, want 0 when dispatched marker exists", calls)
	}
	if _, err := os.Stat(moduleMarkerPath(opts, modulePowerState)); err != nil {
		t.Fatalf("module done marker missing: %v", err)
	}
	if len(result.ModulesApplied) != 0 {
		t.Fatalf("ModulesApplied = %v, want none for anti-repeat fast path", result.ModulesApplied)
	}
}

func TestPowerStateHandlerWaitsBeforeDispatchMarker(t *testing.T) {
	opts := Options{StateDir: t.TempDir()}
	doc := cloudConfigDoc{PowerStateChange: &powerStateSpec{Mode: "reboot", Delay: "5"}}
	var waited time.Duration
	prevSleep := sleepBeforePowerOp
	sleepBeforePowerOp = func(delay time.Duration) {
		waited = delay
		dispatched, err := isPowerStateDispatched(opts)
		if err != nil {
			t.Errorf("isPowerStateDispatched() during delay: %v", err)
		}
		if dispatched {
			t.Error("dispatch marker exists before delay completes")
		}
	}
	t.Cleanup(func() {
		sleepBeforePowerOp = prevSleep
	})

	var runnerDelay time.Duration
	prevRunner := runPowerStateAction
	runPowerStateAction = func(req powerStateRequest) error {
		runnerDelay = req.Delay
		return nil
	}
	t.Cleanup(func() {
		runPowerStateAction = prevRunner
	})

	if err := (powerStateHandler{}).Apply(NewModuleContext(opts, doc, &Result{})); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if waited != 5*time.Second {
		t.Fatalf("waited %s, want 5s", waited)
	}
	if runnerDelay != 0 {
		t.Fatalf("runner delay = %s, want 0 after handler delay", runnerDelay)
	}
	dispatched, err := isPowerStateDispatched(opts)
	if err != nil || !dispatched {
		t.Fatalf("dispatched marker = %t, error = %v, want true", dispatched, err)
	}
}

func TestPowerStateHandlerClearsDispatchMarkerOnRunnerFailure(t *testing.T) {
	root := t.TempDir()
	opts := Options{StateDir: filepath.Join(root, "state")}
	doc := cloudConfigDoc{PowerStateChange: &powerStateSpec{Mode: "halt", Delay: "now"}}

	prevRunner := runPowerStateAction
	runPowerStateAction = func(req powerStateRequest) error {
		return errors.New("boom")
	}
	t.Cleanup(func() {
		runPowerStateAction = prevRunner
	})

	err := (powerStateHandler{}).Apply(NewModuleContext(opts, doc, &Result{}))
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Apply() error = %v, want runner failure", err)
	}
	if _, statErr := os.Stat(powerStateDispatchedPath(opts)); !os.IsNotExist(statErr) {
		t.Fatalf("dispatch marker should be removed on failure, statErr=%v", statErr)
	}
	if _, statErr := os.Stat(moduleMarkerPath(opts, modulePowerState)); !os.IsNotExist(statErr) {
		t.Fatalf("module done marker should not exist on failure, statErr=%v", statErr)
	}
}

func TestPowerStateHandlerRetriesAfterFailureCleanup(t *testing.T) {
	root := t.TempDir()
	opts := Options{StateDir: filepath.Join(root, "state")}
	doc := cloudConfigDoc{PowerStateChange: &powerStateSpec{Mode: "reboot", Delay: "now"}}

	var calls int
	prevRunner := runPowerStateAction
	runPowerStateAction = func(req powerStateRequest) error {
		calls++
		if calls == 1 {
			return errors.New("boom")
		}
		return nil
	}
	t.Cleanup(func() {
		runPowerStateAction = prevRunner
	})

	firstErr := (powerStateHandler{}).Apply(NewModuleContext(opts, doc, &Result{}))
	if firstErr == nil || !strings.Contains(firstErr.Error(), "boom") {
		t.Fatalf("first Apply() error = %v, want runner failure", firstErr)
	}
	if _, statErr := os.Stat(powerStateDispatchedPath(opts)); !os.IsNotExist(statErr) {
		t.Fatalf("dispatch marker should be removed after failed attempt, statErr=%v", statErr)
	}

	second := &Result{}
	if err := (powerStateHandler{}).Apply(NewModuleContext(opts, doc, second)); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("runner calls = %d, want 2 after retry", calls)
	}
	if got := second.ModulesApplied; len(got) != 1 || got[0] != modulePowerState {
		t.Fatalf("second run ModulesApplied = %v, want [%s]", got, modulePowerState)
	}
	if _, err := os.Stat(moduleMarkerPath(opts, modulePowerState)); err != nil {
		t.Fatalf("module done marker missing after successful retry: %v", err)
	}
}

func intRef(v int) *int {
	return &v
}
