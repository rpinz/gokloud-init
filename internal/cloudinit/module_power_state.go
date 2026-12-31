package cloudinit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultPowerStateTimeout = 30 * time.Second

type powerStateHandler struct{}

type powerStateRequest struct {
	Mode    string
	Delay   time.Duration
	Timeout time.Duration
}

var (
	runPowerStateAction = defaultRunPowerStateAction
	sleepBeforePowerOp  = time.Sleep
)

func (powerStateHandler) Name() string {
	return modulePowerState
}

func (powerStateHandler) Stage() moduleStage {
	return moduleStageFinal
}

func (powerStateHandler) Apply(ctx *ModuleContext) error {
	if ctx.Doc.PowerStateChange == nil {
		return nil
	}
	done, err := ctx.IsModuleDone(modulePowerState)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	req, err := buildPowerStateRequest(*ctx.Doc.PowerStateChange)
	if err != nil {
		return err
	}

	dispatched, err := isPowerStateDispatched(ctx.Options)
	if err != nil {
		return err
	}
	if dispatched {
		return ctx.MarkModuleDone(modulePowerState)
	}

	if runPowerStateAction == nil {
		return errors.New("power_state_change runner is not configured")
	}

	if req.Delay > 0 {
		sleepBeforePowerOp(req.Delay)
	}
	action := req
	action.Delay = 0
	if err := markPowerStateDispatched(ctx.Options, req); err != nil {
		return err
	}
	if err := runPowerStateAction(action); err != nil {
		_ = clearPowerStateDispatched(ctx.Options)
		return err
	}
	if err := ctx.MarkModuleDone(modulePowerState); err != nil {
		return err
	}
	ctx.RecordModuleApplied(modulePowerState)
	return nil
}

func buildPowerStateRequest(spec powerStateSpec) (powerStateRequest, error) {
	mode, err := normalizePowerStateMode(spec.Mode)
	if err != nil {
		return powerStateRequest{}, err
	}
	delay, err := parsePowerStateDelay(spec.Delay)
	if err != nil {
		return powerStateRequest{}, err
	}
	timeout, err := parsePowerStateTimeout(spec.Timeout)
	if err != nil {
		return powerStateRequest{}, err
	}
	return powerStateRequest{
		Mode:    mode,
		Delay:   delay,
		Timeout: timeout,
	}, nil
}

func normalizePowerStateMode(raw string) (string, error) {
	mode := strings.TrimSpace(raw)
	switch mode {
	case "poweroff", "halt", "reboot":
		return mode, nil
	default:
		return "", fmt.Errorf("power_state_change.mode: unsupported value %q (supported: poweroff, halt, reboot)", mode)
	}
}

func parsePowerStateTimeout(raw *int) (time.Duration, error) {
	if raw == nil {
		return defaultPowerStateTimeout, nil
	}
	if *raw < 0 {
		return 0, errors.New("power_state_change.timeout: must be >= 0")
	}
	return durationFromSeconds(int64(*raw), "power_state_change.timeout")
}

func parsePowerStateDelay(raw any) (time.Duration, error) {
	if raw == nil {
		return 0, nil
	}
	switch v := raw.(type) {
	case int:
		return durationFromSeconds(int64(v), "power_state_change.delay")
	case int64:
		return durationFromSeconds(v, "power_state_change.delay")
	case int32:
		return durationFromSeconds(int64(v), "power_state_change.delay")
	case float64:
		if math.Trunc(v) != v {
			return 0, errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
		}
		return durationFromSeconds(int64(v), "power_state_change.delay")
	case string:
		return parsePowerStateDelayString(v)
	default:
		return 0, errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
	}
}

func parsePowerStateDelayString(raw string) (time.Duration, error) {
	delay := strings.TrimSpace(raw)
	if delay == "" {
		return 0, errors.New("power_state_change.delay: must be non-empty")
	}
	if delay == "now" {
		return 0, nil
	}
	if strings.HasPrefix(delay, "+") {
		if len(delay) == 1 {
			return 0, errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
		}
		minutes, err := strconv.Atoi(delay[1:])
		if err != nil || minutes < 0 {
			return 0, errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
		}
		return durationFromMinutes(int64(minutes), "power_state_change.delay")
	}
	value, err := strconv.Atoi(delay)
	if err != nil {
		return 0, errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
	}
	return durationFromSeconds(int64(value), "power_state_change.delay")
}

func durationFromSeconds(seconds int64, path string) (time.Duration, error) {
	if seconds < 0 {
		return 0, fmt.Errorf("%s: must be >= 0", path)
	}
	if seconds > math.MaxInt64/int64(time.Second) {
		return 0, fmt.Errorf("%s: value is too large", path)
	}
	return time.Duration(seconds) * time.Second, nil
}

func durationFromMinutes(minutes int64, path string) (time.Duration, error) {
	if minutes < 0 {
		return 0, fmt.Errorf("%s: must be >= 0", path)
	}
	if minutes > math.MaxInt64/int64(time.Minute) {
		return 0, fmt.Errorf("%s: value is too large", path)
	}
	return time.Duration(minutes) * time.Minute, nil
}

func powerStateDispatchedPath(opts Options) string {
	return filepath.Join(opts.StateDir, "modules", modulePowerState+".dispatched")
}

func isPowerStateDispatched(opts Options) (bool, error) {
	_, err := os.Stat(powerStateDispatchedPath(opts))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func markPowerStateDispatched(opts Options, req powerStateRequest) error {
	payload := []byte(fmt.Sprintf(
		"requested_at=%s\nmode=%s\ndelay=%s\ntimeout=%s\n",
		time.Now().UTC().Format(time.RFC3339Nano),
		req.Mode,
		req.Delay,
		req.Timeout,
	))
	return writeFileAtomic(powerStateDispatchedPath(opts), payload, 0o600)
}

func clearPowerStateDispatched(opts Options) error {
	err := os.Remove(powerStateDispatchedPath(opts))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func defaultRunPowerStateAction(req powerStateRequest) error {
	if req.Delay > 0 {
		sleepBeforePowerOp(req.Delay)
	}

	ctx := context.Background()
	cancel := func() {}
	if req.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
	}
	defer cancel()

	cmd := exec.CommandContext(ctx, req.Mode)
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("power_state_change mode=%s timed out after %s", req.Mode, req.Timeout)
		}
		return fmt.Errorf("power_state_change mode=%s failed: %w", req.Mode, err)
	}
	return nil
}
