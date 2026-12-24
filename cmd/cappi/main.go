package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/ai/openai"
	"github.com/LiuBodong/cappi/internal/config"
	"github.com/LiuBodong/cappi/internal/mcp"
	"github.com/LiuBodong/cappi/internal/prompt"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
	"github.com/LiuBodong/cappi/internal/ui"
	"github.com/LiuBodong/cappi/internal/ui/tui"
)

// version 默认 "dev"，发布构建由 -ldflags "-X main.version=..." 覆盖。
var version = "dev"

// Go 本地 VCS 构建写入的伪版本号带 yyyymmddhhmmss 时间戳，不当作正式模块版本展示。
var pseudoVersionPattern = regexp.MustCompile(`[.-]20\d{12}-`)

// effectiveVersion 优先使用 ldflags 注入的版本；未注入时（如 go install ...@版本）
// 回退到 Go 构建信息里的干净模块版本（vX.Y.Z 等 tag 版本）；伪版本号或本地开发构建统一显示 dev。
func effectiveVersion(injected, moduleVersion string) string {
	if injected != "" && injected != "dev" {
		return strings.TrimPrefix(injected, "v")
	}
	if strings.HasPrefix(moduleVersion, "v") && !pseudoVersionPattern.MatchString(moduleVersion) {
		return strings.TrimPrefix(moduleVersion, "v")
	}
	if injected != "" {
		return injected
	}
	return "dev"
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cappi:", err)
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		os.Exit(1)
	}
}

func run() error {
	moduleVersion := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		moduleVersion = info.Main.Version
	}
	version = effectiveVersion(version, moduleVersion)

	var (
		printMode       bool
		modelID         string
		baseURL         string
		showVer         bool
		continueSession bool
		sessionID       string
		noSession       bool
		resume          bool
		forkSession     bool
		noMCP           bool
		mode            string
	)

	cmd := &cobra.Command{
		Use:           "cappi [prompt]",
		Short:         "A minimal terminal coding agent",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if showVer {
				fmt.Println("cappi " + version)
				return nil
			}
			if mode != "text" && mode != "json" {
				return fmt.Errorf("unknown mode %q (use text or json)", mode)
			}

			cfg, err := config.Load()
			if err != nil {
				return err
			}
			models, err := config.LoadModels()
			if err != nil {
				return err
			}
			model, err := resolveModel(cfg, models, modelID, baseURL)
			if err != nil {
				return err
			}
			provider, err := newProvider(model, cfg)
			if err != nil {
				return err
			}

			ctx := cmd.Context()
			cwd, _ := os.Getwd()
			home, err := config.Home()
			if err != nil {
				return err
			}
			userHome, _ := os.UserHomeDir()
			uiCfg, tuiWarnings := config.LoadTUI(home)
			buildBuiltins := func(supportsImages bool) []tools.Tool {
				return []tools.Tool{
					tools.NewRead(cwd, supportsImages),
					tools.NewWrite(cwd),
					tools.NewEdit(cwd),
					tools.NewBash(cwd),
				}
			}
			builtins := buildBuiltins(model.SupportsImages)
			var servers *mcp.Runtime
			if !noMCP {
				startup, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
				servers = mcp.Open(startup, home, cwd, version, model.SupportsImages)
				defer servers.Close()
				err := startup.Err()
				stop()
				if err != nil {
					return err
				}
			}
			buildRegistry := func() *tools.Registry {
				if servers == nil {
					return tools.NewRegistry(builtins...)
				}
				return tools.NewRegistry(append(builtins, servers.Tools...)...)
			}
			registry := buildRegistry()
			instructions, warnings := prompt.LoadAgents(cwd)
			skills := prompt.LoadSkills(cwd)
			modelPrompt := func(resolved config.ResolvedModel) *prompt.ModelInfo {
				if !uiCfg.ModelNameInPrompt {
					return nil
				}
				return &prompt.ModelInfo{
					ID:       resolved.ModelID,
					Name:     resolved.ModelName,
					Provider: resolved.Provider,
				}
			}
			buildPrompt := func(resolved config.ResolvedModel) string {
				return prompt.Build(registry.Tools(), instructions, skills.Skills, modelPrompt(resolved))
			}
			tuiMode := isTTY(os.Stdin) && isTTY(os.Stdout) && !printMode && mode == "text"
			var diagnostics []string
			if servers != nil {
				for _, warning := range servers.Warnings() {
					if tuiMode {
						diagnostics = append(diagnostics, "mcp: "+warning)
					} else {
						fmt.Fprintln(os.Stderr, "mcp:", warning)
					}
				}
			}
			diagnostics = append(diagnostics, warnings...)
			diagnostics = append(diagnostics, skills.Warnings...)
			diagnostics = append(diagnostics, tuiWarnings...)
			if !tuiMode {
				for _, warning := range tuiWarnings {
					fmt.Fprintln(os.Stderr, "tui:", warning)
				}
			}
			if !tuiMode {
				for _, warning := range warnings {
					fmt.Fprintln(os.Stderr, "agents:", warning)
				}
				for _, instruction := range instructions {
					fmt.Fprintln(os.Stderr, "agents:", instruction.Path)
				}
				for _, warning := range skills.Warnings {
					fmt.Fprintln(os.Stderr, "skills:", warning)
				}
				for _, skill := range skills.Skills {
					fmt.Fprintln(os.Stderr, "skills:", skill.Name, skill.Path)
				}
			}
			ag := agent.New(provider, registry, buildPrompt(model), model.MaxOutputTokens, cfg.MaxTurns)
			ag.ConfigureThinking(cfg.ThinkingLevel, model.ThinkingLevels)
			ag.ConfigureQueue(cfg.SteeringMode, cfg.FollowUpMode)
			ag.ConfigureCompaction(agent.Compaction{
				Enabled:          cfg.Compaction.Enabled,
				ContextWindow:    model.ContextWindow,
				ReserveTokens:    cfg.Compaction.ReserveTokens,
				KeepRecentTokens: cfg.Compaction.KeepRecentTokens,
				TriggerRatio:     cfg.Compaction.TriggerRatio,
			})
			ag.ConfigureWorkspace(cwd, cfg.Checkpoint.Enabled)

			var sess agent.Session
			if resume {
				if noSession || printMode || mode == "json" {
					return errors.New("--resume is only available in interactive text mode")
				}
				if continueSession || sessionID != "" {
					return errors.New("--resume cannot be combined with --continue or --session")
				}
				if !isTTY(os.Stdin) || !isTTY(os.Stdout) {
					return errors.New("--resume requires a terminal")
				}
				sess, err = resumeInteractive(home, cwd)
			} else {
				sess, err = openSession(cwd, noSession, continueSession, sessionID)
			}
			if err != nil {
				return err
			}
			if forkSession {
				if noSession {
					return errors.New("--fork cannot be combined with --no-session")
				}
				srcPath := ""
				if manager, ok := sess.(*session.Manager); ok {
					if _, statErr := os.Stat(manager.Path()); statErr == nil {
						srcPath = manager.Path()
					}
				}
				if srcPath == "" {
					latest, latestErr := session.OpenLatest(home, cwd)
					if latestErr == nil && latest != nil {
						srcPath = latest.Path()
						_ = latest.Close()
					}
				}
				if srcPath == "" {
					return errors.New("--fork: no session to fork")
				}
				cloned, cloneErr := session.CloneFrom(home, cwd, srcPath)
				if cloneErr != nil {
					return cloneErr
				}
				_ = sess.Close()
				sess = cloned
			}
			defer ag.Close()
			if manager, ok := sess.(*session.Manager); ok {
				for _, warning := range manager.Warnings() {
					if tuiMode {
						diagnostics = append(diagnostics, warning)
					} else {
						fmt.Fprintln(os.Stderr, "session:", warning)
					}
				}
			}
			ag.AttachSession(sess)
			if mode == "json" {
				return runJSON(ctx, ag, sess, cwd, model.ModelID, noSession, args)
			}
			switchModel := func(selector string) (tui.ModelInfo, error) {
				if models == nil {
					return tui.ModelInfo{}, errors.New("no model catalog")
				}
				resolved, err := resolveSelector(models, selector, baseURL)
				if err != nil {
					return tui.ModelInfo{}, err
				}
				provider, err := newProvider(resolved, cfg)
				if err != nil {
					return tui.ModelInfo{}, err
				}
				if err := ag.SetModel(provider, agent.ModelConfig{
					Provider:       resolved.Provider,
					ID:             resolved.ModelID,
					MaxTokens:      resolved.MaxOutputTokens,
					ContextWindow:  resolved.ContextWindow,
					ThinkingLevels: resolved.ThinkingLevels,
				}, cfg.ThinkingLevel); err != nil {
					return tui.ModelInfo{}, err
				}
				model = resolved
				// 模型切换后同步系统提示词、read 工具和 MCP 工具对图片的支持状态。
				if err := ag.UpdateTools(func() (*tools.Registry, string, error) {
					builtins = buildBuiltins(resolved.SupportsImages)
					if servers != nil {
						servers.SetImages(resolved.SupportsImages)
					}
					registry = buildRegistry()
					return registry, buildPrompt(resolved), nil
				}); err != nil {
					return tui.ModelInfo{}, err
				}
				return tui.ModelInfo{
					Label:          resolved.ModelID,
					Provider:       resolved.Provider,
					Cost:           resolved.Cost,
					ContextWindow:  resolved.ContextWindow,
					SupportsImages: resolved.SupportsImages,
				}, nil
			}
			switchModelPlain := func(selector string) (string, error) {
				info, err := switchModel(selector)
				return info.Label, err
			}

			var modelChoices []ui.ModelChoice
			buildModelChoices := func(catalog *config.ModelsFile) []ui.ModelChoice {
				if catalog == nil {
					return nil
				}
				var choices []ui.ModelChoice
				for providerID, provider := range catalog.Providers {
					for _, entry := range provider.Models {
						choices = append(choices, ui.ModelChoice{
							Selector: providerID + "/" + entry.ID,
							ID:       entry.ID,
							Name:     entry.Name,
						})
					}
				}
				sort.Slice(choices, func(i, j int) bool {
					return choices[i].Selector < choices[j].Selector
				})
				return choices
			}
			modelChoices = buildModelChoices(models)

			setMCPEnabled := func(name string, enabled bool) error {
				return ag.UpdateTools(func() (*tools.Registry, string, error) {
					if err := servers.SetEnabled(ctx, name, enabled); err != nil {
						return nil, "", err
					}
					registry = buildRegistry()
					return registry, buildPrompt(model), nil
				})
			}
			plainCfg := ui.Config{
				Version:       version,
				Model:         model.ModelID,
				Cwd:           cwd,
				Home:          home,
				Models:        modelChoices,
				SwitchModel:   switchModelPlain,
				MCP:           servers,
				SetMCPEnabled: setMCPEnabled,
				Agent:         ag,
			}

			reload := func() tui.ReloadResult {
				var result tui.ReloadResult

				nextCfg, err := config.Load()
				if err != nil {
					result.Warnings = append(result.Warnings, "config: "+err.Error())
					nextCfg = cfg
				}
				nextModels, err := config.LoadModels()
				if err != nil {
					result.Warnings = append(result.Warnings, "models: "+err.Error())
					nextModels = models
				}

				// 保持当前模型不变，只按新配置刷新它的参数。
				nextModel := model
				switch {
				case nextModels != nil && model.Provider != "config":
					if resolved, err := resolveSelector(nextModels, model.Provider+"/"+model.ModelID, baseURL); err != nil {
						result.Warnings = append(result.Warnings, "models: "+err.Error()+" (keeping current model)")
					} else {
						nextModel = resolved
					}
				case nextModels == nil:
					if resolved, err := resolveModel(nextCfg, nil, model.ModelID, baseURL); err != nil {
						result.Warnings = append(result.Warnings, "model: "+err.Error()+" (keeping current model)")
					} else {
						nextModel = resolved
					}
				}

				applyModel := model
				if nextProvider, err := newProvider(nextModel, nextCfg); err != nil {
					result.Warnings = append(result.Warnings, "model: "+err.Error()+" (keeping current provider)")
				} else {
					ag.ApplyModel(nextProvider, agent.ModelConfig{
						Provider:       nextModel.Provider,
						ID:             nextModel.ModelID,
						MaxTokens:      nextModel.MaxOutputTokens,
						ContextWindow:  nextModel.ContextWindow,
						ThinkingLevels: nextModel.ThinkingLevels,
					}, nextCfg.ThinkingLevel)
					model = nextModel
					applyModel = nextModel
					result.Model = &tui.ModelInfo{
						Label:          nextModel.ModelID,
						Provider:       nextModel.Provider,
						Cost:           nextModel.Cost,
						ContextWindow:  nextModel.ContextWindow,
						SupportsImages: nextModel.SupportsImages,
					}
				}

				ag.ConfigureQueue(nextCfg.SteeringMode, nextCfg.FollowUpMode)
				ag.ConfigureTurns(nextCfg.MaxTurns)
				ag.ConfigureCompaction(agent.Compaction{
					Enabled:          nextCfg.Compaction.Enabled,
					ContextWindow:    applyModel.ContextWindow,
					ReserveTokens:    nextCfg.Compaction.ReserveTokens,
					KeepRecentTokens: nextCfg.Compaction.KeepRecentTokens,
					TriggerRatio:     nextCfg.Compaction.TriggerRatio,
				})
				ag.ConfigureWorkspace(cwd, nextCfg.Checkpoint.Enabled)

				nextUI, uiWarnings := config.LoadTUI(home)
				result.UI = nextUI
				uiCfg = nextUI
				result.Warnings = append(result.Warnings, uiWarnings...)
				nextKeymap, keyWarnings := tui.LoadKeymap(home)
				result.Keymap = nextKeymap
				result.Warnings = append(result.Warnings, keyWarnings...)

				nextAgents, agentWarnings := prompt.LoadAgents(cwd)
				nextSkills := prompt.LoadSkills(cwd)
				result.Warnings = append(result.Warnings, agentWarnings...)
				result.Warnings = append(result.Warnings, nextSkills.Warnings...)

				cfg = nextCfg
				models = nextModels
				modelChoices = buildModelChoices(models)
				instructions, skills = nextAgents, nextSkills
				result.Skills = nextSkills.Skills
				result.Agents = nextAgents
				result.Models = tuiModelChoices(modelChoices)
				result.BranchSummary = nextCfg.BranchSummary
				result.CheckpointEnabled = nextCfg.Checkpoint.Enabled

				err = ag.UpdateTools(func() (*tools.Registry, string, error) {
					builtins = buildBuiltins(model.SupportsImages)
					if servers != nil {
						refreshed := mcp.Open(ctx, home, cwd, version, model.SupportsImages)
						old := servers
						servers = refreshed
						registry = buildRegistry()
						old.Close()
						result.Warnings = append(result.Warnings, refreshed.Warnings()...)
					} else {
						registry = buildRegistry()
					}
					return registry, buildPrompt(model), nil
				})
				if err != nil {
					result.Warnings = append(result.Warnings, "tools: "+err.Error())
				}
				result.MCP = servers
				return result
			}

			tuiCfg := tui.Config{
				Version:           version,
				Model:             model.ModelID,
				Provider:          model.Provider,
				Cwd:               cwd,
				Home:              home,
				UserHome:          userHome,
				ContextWindow:     model.ContextWindow,
				Cost:              model.Cost,
				SupportsImages:    model.SupportsImages,
				UI:                uiCfg,
				BranchSummary:     cfg.BranchSummary,
				CheckpointEnabled: cfg.Checkpoint.Enabled,
				Models:            tuiModelChoices(modelChoices),
				SwitchModel:       switchModel,
				SetDefaultModel: func(selector string) error {
					if models == nil {
						return errors.New("no model catalog")
					}
					resolved, err := resolveSelector(models, selector, baseURL)
					if err != nil {
						return err
					}
					canonical := resolved.Provider + "/" + resolved.ModelID
					if err := config.SaveDefaultModel(home, canonical); err != nil {
						return err
					}
					models.Default = canonical
					return nil
				},
				SetDefaultThinking: func(level string) error {
					if err := config.SaveThinkingLevel(home, level); err != nil {
						return err
					}
					// 之后切换模型时 SetModel 会用这个值重置思考等级。
					cfg.ThinkingLevel = level
					return nil
				},
				SetCheckpointEnabled: func(enabled bool) error {
					if err := config.SaveCheckpointEnabled(home, enabled); err != nil {
						return err
					}
					cfg.Checkpoint.Enabled = enabled
					ag.ConfigureWorkspace(cwd, enabled)
					return nil
				},
				Agent:         ag,
				Skills:        skills.Skills,
				Agents:        instructions,
				Diagnostics:   diagnostics,
				Reload:        reload,
				MCP:           servers,
				SetMCPEnabled: setMCPEnabled,
				OnSettingsChange: func(next config.TUIConfig) {
					uiCfg = next
					ag.SetSystemPrompt(buildPrompt(model))
				},
			}

			if printMode {
				text, err := readPrompt(args)
				if err != nil {
					return err
				}
				return runOnce(ctx, ag, text)
			}

			initial := ""
			if len(args) > 0 {
				initial = strings.Join(args, " ")
			}
			if tuiMode {
				return tui.Run(ctx, tuiCfg, initial)
			}
			if len(args) == 0 && !isTTY(os.Stdin) {
				data, err := io.ReadAll(os.Stdin)
				if err != nil {
					return fmt.Errorf("read stdin: %w", err)
				}
				if strings.TrimSpace(string(data)) == "" {
					return errors.New("empty prompt on stdin")
				}
				return runOnce(ctx, ag, string(data))
			}
			return ui.Run(ctx, plainCfg, initial)
		},
	}
	cmd.Flags().BoolVarP(&printMode, "print", "p", false, "run one prompt and print the assistant text")
	cmd.Flags().StringVar(&modelID, "model", "", "override model id or provider/model")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "override API base URL")
	cmd.Flags().BoolVar(&continueSession, "continue", false, "continue the latest session in this directory")
	cmd.Flags().StringVar(&sessionID, "session", "", "continue a specific session id")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "alias for --session")
	cmd.Flags().BoolVar(&forkSession, "fork", false, "fork the current/latest session into a new session")
	cmd.Flags().BoolVar(&noSession, "no-session", false, "do not persist the session")
	cmd.Flags().BoolVar(&resume, "resume", false, "pick a session to resume")
	cmd.Flags().StringVar(&mode, "mode", "text", "output mode: text or json")
	cmd.Flags().BoolVar(&showVer, "version", false, "print version")

	cmd.Flags().BoolVar(&noMCP, "no-mcp", false, "disable all MCP servers for this run")
	cmd.AddCommand(newMCPCommand())
	// Positional arguments that aren't subcommands are prompts.
	cmd.Args = cobra.ArbitraryArgs
	return cmd.ExecuteContext(context.Background())
}

func runJSON(ctx context.Context, ag *agent.Agent, sess agent.Session, cwd, model string, noSession bool, args []string) error {
	if len(args) == 0 && isTTY(os.Stdin) {
		return errors.New("no prompt; pass one as an argument")
	}
	prompt, err := readPrompt(args)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	out := ui.NewJSON(os.Stdout)
	id := "none"
	if !noSession && sess != nil {
		id = sess.ID()
	}
	if err := out.Session(id, cwd, model); err != nil {
		return err
	}
	ag.SetEmit(out.Emit)
	_, err = ag.Run(ctx, prompt)
	return err
}

func openSession(cwd string, noSession, continueSession bool, id string) (agent.Session, error) {
	if noSession {
		return session.NewMemory(), nil
	}
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	if id != "" {
		return session.OpenByID(home, cwd, id)
	}
	if continueSession {
		m, err := session.OpenLatest(home, cwd)
		if err != nil {
			return nil, err
		}
		if m != nil {
			return m, nil
		}
	}
	return session.NewManager(home, cwd)
}

func resolveModel(cfg config.Config, models *config.ModelsFile, modelID, baseURL string) (config.ResolvedModel, error) {
	if models != nil {
		selector := modelID
		if selector == "" {
			selector = os.Getenv("CAPPI_MODEL")
		}
		if selector == "" {
			selector = models.Default
		}
		if selector == "" {
			selector = cfg.Model.ID
		}
		return resolveSelector(models, selector, baseURL)
	}

	cfg.ApplyEnv()
	if modelID != "" {
		cfg.Model.ID = modelID
	}
	if baseURL != "" {
		cfg.Model.BaseURL = baseURL
	}
	if cfg.Model.ID == "" {
		fmt.Fprintln(os.Stderr, "model is not configured. Create ~/.cappi/models.json:\n"+config.ModelsExample())
		return config.ResolvedModel{}, errors.New("model id is required")
	}
	return config.ResolvedModel{
		Provider:        "config",
		ModelID:         cfg.Model.ID,
		BaseURL:         cfg.Model.BaseURL,
		APIKey:          cfg.APIKey(),
		Headers:         cfg.Model.ExtraHeaders,
		Temperature:     cfg.Model.Temperature,
		Stream:          cfg.Model.Stream,
		ContextWindow:   cfg.Model.ContextWindow,
		MaxOutputTokens: cfg.Model.MaxOutputTokens,
		SupportsImages:  cfg.Model.SupportsImages,
		Reasoning:       cfg.Model.ReasoningContent,
	}, nil
}

func resolveSelector(models *config.ModelsFile, selector, baseURL string) (config.ResolvedModel, error) {
	model, err := models.Resolve(selector)
	if err != nil {
		return config.ResolvedModel{}, err
	}
	if v := os.Getenv("CAPPI_BASE_URL"); v != "" {
		model.BaseURL = v
	}
	if baseURL != "" {
		model.BaseURL = baseURL
	}
	if v := os.Getenv("CAPPI_API_KEY"); v != "" {
		model.APIKey = v
	}
	return model, nil
}

func resumeInteractive(home, cwd string) (agent.Session, error) {
	infos, err := session.List(home, cwd)
	if err != nil {
		return nil, err
	}
	if len(infos) == 0 {
		fmt.Fprintln(os.Stderr, "no sessions")
		return session.NewManager(home, cwd)
	}
	var info *session.Info
	if isTTY(os.Stdin) && isTTY(os.Stdout) {
		info, err = tui.PickSession(infos)
	} else {
		info, err = pickSession(infos, os.Stdin, os.Stdout)
	}
	if err != nil {
		return nil, err
	}
	if info == nil {
		return session.NewManager(home, cwd)
	}
	return session.Open(info.Path, cwd)
}

func pickSession(infos []session.Info, in io.Reader, out io.Writer) (*session.Info, error) {
	fmt.Fprintln(out, "sessions:")
	for i, info := range infos {
		fmt.Fprintf(out, "  %2d. %s  %d messages  %s\n",
			i+1, info.ID, info.Messages, info.Modified.Local().Format("2006-01-02 15:04"))
	}

	reader := bufio.NewReader(in)
	for {
		fmt.Fprint(out, "select 1-N (empty for new): ")
		line, readErr := reader.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, readErr
		}
		input := strings.TrimSpace(line)
		if input == "" {
			return nil, nil
		}
		n, err := strconv.Atoi(input)
		if err != nil || n < 1 || n > len(infos) {
			fmt.Fprintln(out, "invalid selection")
			if errors.Is(readErr, io.EOF) {
				return nil, nil
			}
			continue
		}
		return &infos[n-1], nil
	}
}

func newProvider(model config.ResolvedModel, cfg config.Config) (*openai.Client, error) {
	if model.APIKey == "" {
		return nil, fmt.Errorf("no API key for provider %q: set apiKey/apiKeyEnv in models.json or CAPPI_API_KEY", model.Provider)
	}
	temperature := model.Temperature
	if temperature == nil {
		temperature = cfg.Model.Temperature
	}
	stream := model.Stream
	if stream == nil {
		stream = cfg.Model.Stream
	}
	return openai.New(openai.Config{
		APIKey:                  model.APIKey,
		BaseURL:                 model.BaseURL,
		Model:                   model.ModelID,
		MaxTokens:               model.MaxOutputTokens,
		Temperature:             temperature,
		Stream:                  stream,
		MaxTokensField:          cfg.Model.MaxTokensField,
		StreamUsage:             cfg.Model.StreamUsage,
		Reasoning:               model.Reasoning,
		NonNullAssistantContent: cfg.Model.NonNullAssistantContent,
		ToolResultName:          cfg.Model.ToolResultName,
		ExtraHeaders:            mergeHeaders(model.Headers, cfg.Model.ExtraHeaders),
		ExtraBody:               model.ExtraBody,
		ThinkingPath:            model.ThinkingPath,
		ThinkingLevels:          model.ThinkingLevels,
	}), nil
}

func mergeHeaders(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(override))
	for key, value := range base {
		out[key] = value
	}
	for key, value := range override {
		out[key] = value
	}
	return out
}

func readPrompt(args []string) (string, error) {
	if len(args) > 0 {
		return strings.Join(args, " "), nil
	}
	if !isTTY(os.Stdin) {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		if strings.TrimSpace(string(data)) == "" {
			return "", errors.New("empty prompt on stdin")
		}
		return string(data), nil
	}
	return "", errors.New("no prompt; pass one as an argument or use -p")
}

func runOnce(ctx context.Context, ag *agent.Agent, prompt string) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	msg, err := ag.Run(ctx, prompt)
	if err != nil {
		return err
	}

	text := msg.Text()
	if text != "" {
		fmt.Print(text)
		if !strings.HasSuffix(text, "\n") {
			fmt.Println()
		}
	}
	if msg.StopReason == ai.StopError {
		return errors.New("model stopped with an error (content filter)")
	}
	if text == "" && msg.StopReason == ai.StopLength {
		return errors.New("output was truncated by the token limit")
	}
	return nil
}

func isTTY(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func tuiModelChoices(choices []ui.ModelChoice) []tui.ModelChoice {
	out := make([]tui.ModelChoice, len(choices))
	for i, choice := range choices {
		out[i] = tui.ModelChoice{Selector: choice.Selector, ID: choice.ID, Name: choice.Name}
	}
	return out
}
