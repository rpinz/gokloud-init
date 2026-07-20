package cloudinit

import (
	"fmt"
	"sort"
	"strings"
)

type moduleStage string

const (
	moduleStageBootstrap moduleStage = "bootstrap"
	moduleStageConfig    moduleStage = "config"
	moduleStageFinal     moduleStage = "final"
)

var moduleStageOrder = []moduleStage{moduleStageBootstrap, moduleStageConfig, moduleStageFinal}

type moduleHandler interface {
	Name() string
	Stage() moduleStage
	Apply(ctx *ModuleContext) error
}

type ModuleContext struct {
	Options Options
	Doc     cloudConfigDoc
	Result  *Result
}

func NewModuleContext(opts Options, doc cloudConfigDoc, result *Result) *ModuleContext {
	return &ModuleContext{Options: opts, Doc: doc, Result: result}
}

func (ctx *ModuleContext) IsModuleDone(module string) (bool, error) {
	return isModuleDone(ctx.Options, module)
}

func (ctx *ModuleContext) MarkModuleDone(module string) error {
	return markModuleDone(ctx.Options, module)
}

func (ctx *ModuleContext) RecordModuleApplied(module string) {
	ctx.Result.ModulesApplied = append(ctx.Result.ModulesApplied, module)
}

func runModuleHandlers(ctx *ModuleContext, handlers []moduleHandler) error {
	byStage := map[moduleStage][]moduleHandler{}
	for _, handler := range handlers {
		byStage[handler.Stage()] = append(byStage[handler.Stage()], handler)
	}

	for _, stage := range moduleStageOrder {
		stageHandlers := byStage[stage]
		for _, handler := range stageHandlers {
			if err := handler.Apply(ctx); err != nil {
				return err
			}
		}
		delete(byStage, stage)
	}

	if len(byStage) > 0 {
		unknown := make([]string, 0, len(byStage))
		for stage := range byStage {
			unknown = append(unknown, string(stage))
		}
		sort.Strings(unknown)
		return fmt.Errorf("unsupported module stages: %s", strings.Join(unknown, ", "))
	}

	return nil
}

func defaultModuleHandlers() []moduleHandler {
	return []moduleHandler{
		storageHandler{},
		mountsHandler{},
		writeFilesHandler{},
		sshKeysHandler{},
		hostnameHandler{},
		timezoneHandler{},
		ntpHandler{},
		caCertsHandler{},
		powerStateHandler{},
	}
}
