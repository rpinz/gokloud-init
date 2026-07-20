package cloudinit

import (
	"reflect"
	"strings"
	"testing"
)

type testModuleHandler struct {
	name  string
	stage moduleStage
	calls *[]string
}

func (h testModuleHandler) Name() string {
	return h.name
}

func (h testModuleHandler) Stage() moduleStage {
	return h.stage
}

func (h testModuleHandler) Apply(ctx *ModuleContext) error {
	*h.calls = append(*h.calls, h.name)
	ctx.RecordModuleApplied(h.name)
	return nil
}

func TestRunModuleHandlersOrdersByStageDeterministically(t *testing.T) {
	var calls []string
	result := &Result{}
	ctx := NewModuleContext(Options{}, cloudConfigDoc{}, result)

	handlers := []moduleHandler{
		testModuleHandler{name: "config-first", stage: moduleStageConfig, calls: &calls},
		testModuleHandler{name: "bootstrap", stage: moduleStageBootstrap, calls: &calls},
		testModuleHandler{name: "final", stage: moduleStageFinal, calls: &calls},
		testModuleHandler{name: "config-second", stage: moduleStageConfig, calls: &calls},
	}

	if err := runModuleHandlers(ctx, handlers); err != nil {
		t.Fatalf("runModuleHandlers() error = %v", err)
	}

	want := []string{"bootstrap", "config-first", "config-second", "final"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	if !reflect.DeepEqual(result.ModulesApplied, want) {
		t.Fatalf("ModulesApplied = %v, want %v", result.ModulesApplied, want)
	}
}

func TestRunModuleHandlersRejectsUnknownStage(t *testing.T) {
	var calls []string
	ctx := NewModuleContext(Options{}, cloudConfigDoc{}, &Result{})
	err := runModuleHandlers(ctx, []moduleHandler{
		testModuleHandler{name: "mystery", stage: moduleStage("unknown"), calls: &calls},
	})
	if err == nil {
		t.Fatalf("runModuleHandlers() error = nil, want unsupported stage")
	}
	if !strings.Contains(err.Error(), "unsupported module stages: unknown") {
		t.Fatalf("runModuleHandlers() error = %v, want unsupported stage message", err)
	}
}
