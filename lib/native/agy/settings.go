package agy

import (
	"context"
	"fmt"
	"slices"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
)

// permissionModes maps agy's session modes to AgentAPI's permission
// modes. accept-edits, which approves edits but asks for the rest, has
// none: the settings show it as a mode of the agent's own, and the adapter
// approves only the edits agy still asks for in it. agy has no mode that
// approves everything: bypass is the adapter's, which approves each
// request itself (see openPermission).
var permissionModes = map[string]agentstate.PermissionMode{
	"default": agentstate.PermissionModeAsk,
	"auto":    agentstate.PermissionModeAuto,
	"plan":    agentstate.PermissionModePlan,
}

// bypassMode is agy's mode while the adapter approves for it: agy asks for
// every edit and command in default, which the adapter approves.
const bypassMode = "default"

// acceptEditsMode is agy's mode that approves edits by itself.
const acceptEditsMode = "accept-edits"

// Config option categories of ACP.
const (
	categoryModel  = "model"
	categoryEffort = "thought_level"
)

// modeFor is agy's mode for a permission mode, among modes.
func modeFor(mode agentstate.PermissionMode, modes []sessionMode) (string, bool) {
	if mode == agentstate.PermissionModeBypass {
		return bypassMode, true
	}
	for _, m := range modes {
		if permissionModes[m.ID] == mode {
			return m.ID, true
		}
	}
	return "", false
}

// configOf returns the session's option of the category.
func (a *Adapter) configOf(category string) (configOption, bool) {
	i := slices.IndexFunc(a.config, func(o configOption) bool { return o.Category == category })
	if i < 0 {
		return configOption{}, false
	}
	return a.config[i], true
}

// setConfig takes in the session's options from a session/new or
// session/load result, a set_config_option result or a
// config_option_update. Call with a.mu held.
func (a *Adapter) setConfig(options []configOption) {
	a.config = options
	if o, ok := a.configOf(categoryModel); ok {
		a.modelID = o.current()
	}
	if o, ok := a.configOf(categoryEffort); ok {
		a.effort = o.current()
	}
}

// Settings implements native.Configurable: the permission mode, the model
// and the thinking level of the session.
func (a *Adapter) Settings() agentstate.Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := agentstate.Settings{PermissionMode: permissionModes[a.modeID], Model: a.modelID, Effort: a.effort}
	if a.bypass {
		s.PermissionMode = agentstate.PermissionModeBypass
	}
	return s
}

// SettingOptions implements native.Configurable: bypass and the modes
// session/new offered, and its models, each with the thinking levels. agy
// lists each model once per thinking level in availableModels
// (gemini-4-neon-high), and once in its model option, beside the thinking
// level option: the options win.
// With --dangerously-skip-permissions agy approves everything itself,
// so bypass is the only mode.
func (a *Adapter) SettingOptions(context.Context) (native.SettingOptions, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	options := native.SettingOptions{PermissionModes: []agentstate.PermissionMode{agentstate.PermissionModeBypass}, Models: []native.ModelOption{}}
	if !a.skipsPermissions {
		for _, m := range a.modes {
			if mode, ok := permissionModes[m.ID]; ok && !slices.Contains(options.PermissionModes, mode) {
				options.PermissionModes = append(options.PermissionModes, mode)
			}
		}
	}
	var efforts []string
	var defaultEffort string
	if o, ok := a.configOf(categoryEffort); ok {
		for _, v := range o.values() {
			efforts = append(efforts, v.Value)
		}
		defaultEffort = o.current()
	}
	model := func(id, name, description string) native.ModelOption {
		return native.ModelOption{ID: id, Name: name, Description: description, Efforts: efforts, DefaultEffort: defaultEffort}
	}
	if o, ok := a.configOf(categoryModel); ok {
		for _, v := range o.values() {
			options.Models = append(options.Models, model(v.Value, v.Name, v.Description))
		}
	} else {
		for _, m := range a.models {
			options.Models = append(options.Models, model(m.ModelID, m.Name, m.Description))
		}
	}
	return options, nil
}

// ApplySettings implements native.Configurable with session/set_mode,
// session/set_model and session/set_config_option. Bypass keeps agy in
// its default mode and has the adapter approve its requests.
func (a *Adapter) ApplySettings(ctx context.Context, s agentstate.Settings) error {
	if err := a.sess.Ready(); err != nil {
		return err
	}
	options, err := a.SettingOptions(ctx)
	if err != nil {
		return err
	}
	if err := options.Check(s, a.Settings()); err != nil {
		return err
	}
	if s.Provider != "" && s.Provider != agentstate.ProviderDefault {
		return fmt.Errorf("%w: Antigravity CLI can't switch providers", native.ErrInvalidSetting)
	}
	a.mu.Lock()
	sessionID, modes, models, skips := a.sessionID, a.modes, a.models, a.skipsPermissions
	modelConfig, hasModelConfig := a.configOf(categoryModel)
	effortConfig, hasEffortConfig := a.configOf(categoryEffort)
	a.mu.Unlock()
	if s.PermissionMode != "" && !skips {
		mode, _ := modeFor(s.PermissionMode, modes)
		if err := a.request(ctx, "session/set_mode", setModeParams{SessionID: sessionID, ModeID: mode}, nil); err != nil {
			return fmt.Errorf("change the mode: %w", err)
		}
		a.mu.Lock()
		a.modeID = mode
		a.bypass = s.PermissionMode == agentstate.PermissionModeBypass
		a.mu.Unlock()
		if s.PermissionMode == agentstate.PermissionModeBypass {
			a.sess.Post(a.approvePermissions)
		}
	}
	if s.Model != "" {
		switch {
		case hasModelConfig:
			if err := a.setConfigOption(ctx, modelConfig.ID, s.Model); err != nil {
				return fmt.Errorf("change the model: %w", err)
			}
		case len(models) > 0:
			if err := a.request(ctx, "session/set_model", setModelParams{SessionID: sessionID, ModelID: s.Model}, nil); err != nil {
				return fmt.Errorf("change the model: %w", err)
			}
			a.mu.Lock()
			a.modelID = s.Model
			a.mu.Unlock()
		}
	}
	if s.Effort != "" && hasEffortConfig {
		if err := a.setConfigOption(ctx, effortConfig.ID, s.Effort); err != nil {
			return fmt.Errorf("change the thinking level: %w", err)
		}
	}
	return nil
}

// setConfigOption sets one of the session's options; agy answers with
// all of them.
func (a *Adapter) setConfigOption(ctx context.Context, id, value string) error {
	a.mu.Lock()
	sessionID := a.sessionID
	a.mu.Unlock()
	var res setConfigOptionResult
	if err := a.request(ctx, "session/set_config_option", setConfigOptionParams{SessionID: sessionID, ConfigID: id, Value: value}, &res); err != nil {
		return err
	}
	a.mu.Lock()
	if res.ConfigOptions != nil {
		a.setConfig(res.ConfigOptions)
	} else if i := slices.IndexFunc(a.config, func(o configOption) bool { return o.ID == id }); i >= 0 {
		a.config[i].CurrentValue = []byte(fmt.Sprintf("%q", value))
		a.setConfig(a.config)
	}
	a.mu.Unlock()
	return nil
}
