package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
)

// thinkingLevels are Pi's thinking levels, from the least to the most.
var thinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

// piModel is a model of get_state and get_available_models.
type piModel struct {
	Provider  string   `json:"provider"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Input     []string `json:"input"`
	Reasoning bool     `json:"reasoning"`
	// ContextWindow is how many tokens the model's context holds.
	ContextWindow int64 `json:"contextWindow"`
	// ThinkingLevelMap maps a level to the provider's value; null means
	// the model doesn't have the level.
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap"`
}

// modelID is the value of the model setting for m.
func (m *piModel) modelID() string { return m.Provider + "/" + m.ID }

// levels returns the thinking levels m supports, as Pi's
// getSupportedThinkingLevels does: none to choose from for a model that
// doesn't reason, and xhigh and max only where the model maps them.
func (m *piModel) levels() []string {
	if !m.Reasoning {
		return nil
	}
	var levels []string
	for _, level := range thinkingLevels {
		mapped, ok := m.ThinkingLevelMap[level]
		if (ok && mapped == nil) || (!ok && (level == "xhigh" || level == "max")) {
			continue
		}
		levels = append(levels, level)
	}
	return levels
}

// setModelCommand is set_model.
type setModelCommand struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Provider string `json:"provider"`
	ModelID  string `json:"modelId"`
}

func (c setModelCommand) withID(id string) any {
	c.ID = id
	return c
}

// setThinkingLevelCommand is set_thinking_level.
type setThinkingLevelCommand struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Level string `json:"level"`
}

func (c setThinkingLevelCommand) withID(id string) any {
	c.ID = id
	return c
}

// thinkingLevelChanged is thinking_level_changed.
type thinkingLevelChanged struct {
	Level string `json:"level"`
}

// stateSettings returns the settings a session state reports.
func stateSettings(state sessionState) agentstate.Settings {
	if !state.hasModel() {
		return agentstate.Settings{}
	}
	settings := agentstate.Settings{Model: state.Model.modelID()}
	if state.Model.Reasoning {
		settings.Effort = state.ThinkingLevel
	}
	return settings
}

// setModelInfo records what the session's model m says beyond the
// settings: its context window, and whether it takes images.
func (a *Adapter) setModelInfo(m *piModel) {
	if m == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if m.ID != "" {
		a.contextWindow = m.ContextWindow
	}
	if m.Input != nil {
		a.caps.Images = slices.Contains(m.Input, "image")
	}
}

// contextUsed records how full the context is after an assistant message's
// model call. Event loop only.
func (a *Adapter) contextUsed(usage *messageUsage) {
	a.mu.Lock()
	window := a.contextWindow
	a.mu.Unlock()
	tokens := usage.contextTokens()
	if window <= 0 || tokens <= 0 {
		return
	}
	a.loop.usage.Context = &agentstate.ContextUsage{Used: int(tokens), Size: int(window)}
	native.ReportUsage(a.sess.Sink(), a.loop.usage)
}

// setSettings records the settings.
func (a *Adapter) setSettings(settings agentstate.Settings) {
	a.updateSettings(func(s *agentstate.Settings) { *s = settings })
}

// updateSettings changes the settings with f in one locked step, so the
// event loop and ApplySettings can't undo each other's change. It returns
// the settings, whether they changed, and whether an ApplySettings is
// under way.
func (a *Adapter) updateSettings(f func(*agentstate.Settings)) (settings agentstate.Settings, changed, applying bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	before := a.settings
	f(&a.settings)
	return a.settings, a.settings != before, a.applying > 0
}

// handleThinkingLevel follows a thinking level Pi changed, by a switch or
// because a new model clamped it. Event loop only.
func (a *Adapter) handleThinkingLevel(level string) {
	settings, changed, applying := a.updateSettings(func(s *agentstate.Settings) {
		// A model that doesn't reason has no effort to follow.
		if s.Effort != "" {
			s.Effort = level
		}
	})
	if changed && !applying {
		native.ReportSettings(a.sess.Sink(), settings)
	}
}

// Settings implements native.Configurable. Pi has no permission modes: it
// runs tools without asking.
func (a *Adapter) Settings() agentstate.Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings
}

// SettingOptions implements native.Configurable: the models Pi has a
// provider for.
func (a *Adapter) SettingOptions(ctx context.Context) (native.SettingOptions, error) {
	a.mu.Lock()
	models := a.models
	a.mu.Unlock()
	if models == nil {
		res, err := a.query(ctx, simpleCommand{Type: "get_available_models"})
		if err != nil {
			return native.SettingOptions{}, fmt.Errorf("list the models: %w", err)
		}
		var data struct {
			Models []piModel `json:"models"`
		}
		if err := a.drift.Decode("get_available_models response", res, &data); err != nil {
			return native.SettingOptions{}, fmt.Errorf("list the models: %w", err)
		}
		models = []native.ModelOption{}
		for _, m := range data.Models {
			models = append(models, native.ModelOption{ID: m.modelID(), Name: m.Name, Description: m.Provider, Efforts: m.levels()})
		}
		a.mu.Lock()
		a.models = models
		a.mu.Unlock()
	}
	return native.SettingOptions{PermissionModes: []agentstate.PermissionMode{}, Models: slices.Clone(models)}, nil
}

// ApplySettings implements native.Configurable. Pi fits the thinking level
// to a new model by itself; the state it reports afterwards says which.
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
	a.mu.Lock()
	a.applying++
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.applying--
		a.mu.Unlock()
	}()
	if s.Model != "" {
		if err := a.applyModel(ctx, s.Model); err != nil {
			return err
		}
	}
	if s.Effort != "" {
		if err := a.command(ctx, setThinkingLevelCommand{Type: "set_thinking_level", Level: s.Effort}); err != nil {
			return fmt.Errorf("change the thinking level: %w", err)
		}
	}
	res, err := a.query(ctx, simpleCommand{Type: "get_state"})
	if err != nil {
		return fmt.Errorf("read the settings: %w", err)
	}
	var state sessionState
	if err := a.drift.Decode("get_state response", res, &state); err != nil {
		return fmt.Errorf("read the settings: %w", err)
	}
	a.setSettings(stateSettings(state))
	a.setModelInfo(state.Model)
	return nil
}

// applyModel switches to model, a provider/id.
func (a *Adapter) applyModel(ctx context.Context, model string) error {
	provider, id, _ := strings.Cut(model, "/")
	res, err := a.query(ctx, setModelCommand{Type: "set_model", Provider: provider, ModelID: id})
	if err != nil {
		return fmt.Errorf("switch the model: %w", err)
	}
	// The answer is the new model: the settings say so from now on, also
	// if what follows fails.
	var m piModel
	if json.Unmarshal(res, &m) == nil && m.ID != "" {
		a.updateSettings(func(settings *agentstate.Settings) {
			settings.Model = m.modelID()
			if !m.Reasoning {
				settings.Effort = ""
			}
		})
		a.setModelInfo(&m)
	}
	return nil
}

// Compact implements native.Compacter: Pi summarizes the session, and
// answers once it has (compaction_end reports a failure).
func (a *Adapter) Compact(ctx context.Context) error {
	if err := a.sess.Ready(); err != nil {
		return err
	}
	if a.sess.TurnActive() {
		return native.ErrTurnActive
	}
	if err := a.command(ctx, simpleCommand{Type: "compact"}); err != nil {
		return fmt.Errorf("compact the session: %w", err)
	}
	return nil
}

// command sends a command and waits for its success.
func (a *Adapter) command(ctx context.Context, cmd command) error {
	_, err := a.query(ctx, cmd)
	return err
}

// query sends a command and waits for its data, or the error of the
// command or of Pi's answer.
func (a *Adapter) query(ctx context.Context, cmd command) (json.RawMessage, error) {
	res, err := a.request(ctx, cmdQuery, cmd)
	if err == nil {
		err = res.err
	}
	return res.data, err
}
