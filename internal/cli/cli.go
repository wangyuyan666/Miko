package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/wangyuyan666/Miko/internal/config"
	"github.com/wangyuyan666/Miko/internal/manager"
	"github.com/wangyuyan666/Miko/internal/scripts"
	"github.com/wangyuyan666/Miko/internal/server"
	"github.com/wangyuyan666/Miko/internal/service"
	"github.com/wangyuyan666/Miko/internal/sysproxy"
)

var Version = "1.0.0"

// Run executes the miko CLI with os.Args[1:].
func Run(args []string) error {
	var homeDir string
	// Parse global flags before the subcommand.
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch {
		case args[0] == "-h" || args[0] == "--help":
			printUsage()
			return nil
		case args[0] == "-v" || args[0] == "--version":
			fmt.Printf("miko %s\n", Version)
			return nil
		case args[0] == "--home" || args[0] == "-home":
			if len(args) < 2 {
				return fmt.Errorf("--home requires a directory path")
			}
			homeDir = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--home="):
			homeDir = strings.TrimPrefix(args[0], "--home=")
			args = args[1:]
		default:
			return fmt.Errorf("unknown global flag %q (run `miko --help`)", args[0])
		}
	}

	if len(args) == 0 {
		mgr, err := manager.New(homeDir)
		if err != nil {
			return err
		}
		return runInteractiveMenu(context.Background(), mgr)
	}

	cmd := args[0]
	subArgs := args[1:]

	if cmd == "help" {
		printUsage()
		return nil
	}
	if cmd == "version" {
		fmt.Printf("miko %s\n", Version)
		return nil
	}

	mgr, err := manager.New(homeDir)
	if err != nil {
		return err
	}
	ctx := context.Background()

	switch cmd {
	case "init":
		return cmdInit(mgr)
	case "start":
		return cmdStart(ctx, mgr, subArgs)
	case "status":
		return cmdStatus(ctx, mgr)
	case "show":
		return cmdShow(mgr)
	case "add":
		return cmdAdd(ctx, mgr, subArgs)
	case "list", "ls":
		return cmdList(mgr)
	case "use":
		return cmdUse(ctx, mgr, subArgs)
	case "sync":
		return cmdSync(ctx, mgr, subArgs)
	case "replace":
		return cmdReplace(ctx, mgr, subArgs)
	case "rm", "remove":
		return cmdRemove(mgr, subArgs)
	case "backups":
		return cmdBackups(mgr)
	case "rollback":
		return cmdRollback(ctx, mgr, subArgs)
	case "override":
		return cmdOverride(ctx, mgr, subArgs)
	case "tun":
		return cmdTUN(ctx, mgr, subArgs)
	case "sysproxy":
		return cmdSysProxy(ctx, mgr, subArgs)
	case "config":
		return cmdConfig(mgr, subArgs)
	case "core":
		return cmdCore(ctx, mgr, subArgs)
	case "service":
		return cmdService(mgr, subArgs)
	case "reload":
		return cmdReload(ctx, mgr)
	case "scripts":
		return cmdScripts(mgr)
	case "update", "self-update":
		return cmdSelfUpdate(ctx, mgr)
	case "uninstall":
		return cmdUninstall(mgr, subArgs)
	case "serve":
		return cmdServe(mgr, subArgs)
	default:
		return fmt.Errorf("unknown command %q (run `miko --help`)", cmd)
	}
}

func cmdInit(mgr *manager.Manager) error {
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	if _, err := mgr.SaveSettings(cfg); err != nil {
		return err
	}
	fmt.Printf("Initialized miko in %s\n", mgr.Store.Root)
	fmt.Printf("  Settings:      %s\n", mgr.Store.SettingsPath())
	fmt.Printf("  Target config: %s\n", cfg.TargetConfig)
	fmt.Printf("  Mihomo API:    %s\n", cfg.APIURL)
	fmt.Printf("  WebUI link:    %s\n", cfg.WebUIURL)
	return nil
}

func cmdStart(ctx context.Context, mgr *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	cfgSrc := fs.String("config", "", "remote URL or local YAML file to use if no config is active")
	profName := fs.String("name", "default", "profile name used with --config")
	daemon := fs.Bool("daemon", true, "macOS: install as root LaunchDaemon (required for TUN mode)")
	if _, err := parseFlagsMixed(fs, args); err != nil {
		return err
	}
	return smartStart(ctx, mgr, *cfgSrc, *profName, *daemon, nil)
}

// smartStart brings Mihomo from zero to running in one step:
// 1. Install mihomo binary if missing
// 2. Install Zashboard WebUI if missing (best-effort)
// 3. Add/apply config if provided or missing
// 4. Register & start service (or start/reload if already installed)
func smartStart(ctx context.Context, mgr *manager.Manager, cfgSrc, profName string, daemon bool, askDaemon func() (bool, bool)) error {
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}

	// Step 1: Ensure mihomo binary exists
	binPath := service.ResolveBinaryPath(cfg.MihomoBinary)
	if _, err := os.Stat(binPath); err != nil {
		fmt.Println("[1/4] Mihomo binary not found — installing latest official release...")
		tag, installedPath, err := service.InstallCore(ctx, binPath, cfg.ProxyURL)
		if err != nil {
			return fmt.Errorf("auto-install mihomo core: %w", err)
		}
		cfg.MihomoBinary = installedPath
		if _, err := mgr.SaveSettings(cfg); err != nil {
			return err
		}
		fmt.Printf("  [ok] Installed Mihomo %s -> %s\n", tag, installedPath)
	}

	// Step 2: Ensure Zashboard WebUI exists (best-effort)
	uiDir := cfg.WorkDir + string(os.PathSeparator) + "ui"
	if _, err := os.Stat(uiDir); err != nil {
		fmt.Println("[2/4] Zashboard WebUI not found — installing...")
		if installedUI, err := service.InstallWebUI(ctx, cfg.WorkDir, cfg.ProxyURL); err != nil {
			fmt.Printf("  [warn] Skipped WebUI install: %v\n", err)
		} else {
			fmt.Printf("  [ok] Installed Zashboard -> %s\n", installedUI)
		}
	}

	// Step 3: Ensure target config exists (or apply provided --config)
	if strings.TrimSpace(cfgSrc) != "" {
		fmt.Printf("[3/4] Applying config %q...\n", cfgSrc)
		_, profiles, err := mgr.ListProfiles()
		if err != nil {
			return err
		}
		exists := false
		for _, p := range profiles {
			if p.Name == profName {
				exists = true
				break
			}
		}
		if exists {
			_, applied, err := mgr.ReplaceProfile(ctx, manager.ReplaceProfileInput{
				Name:   profName,
				Source: cfgSrc,
				Apply:  true,
			})
			if err != nil {
				return err
			}
			if applied != nil {
				printApplyResult(*applied)
			}
		} else {
			_, applied, err := mgr.AddProfile(ctx, manager.AddProfileInput{
				Name:     profName,
				Source:   cfgSrc,
				Activate: true,
			})
			if err != nil {
				return err
			}
			if applied != nil {
				printApplyResult(*applied)
			}
		}
	} else if _, err := os.Stat(cfg.TargetConfig); err != nil {
		active, _, _ := mgr.ListProfiles()
		if active != "" {
			fmt.Printf("[3/4] Applying active profile %q...\n", active)
			res, err := mgr.UseProfile(ctx, active)
			if err != nil {
				return err
			}
			printApplyResult(res)
		} else {
			return fmt.Errorf("no config found at %s (pass --config <url|file> or add a profile first)", cfg.TargetConfig)
		}
	}

	// Step 4: Register & start (or start/reload) Mihomo system service
	svc := service.GetStatus(cfg)
	switch {
	case !svc.Installed:
		if askDaemon != nil {
			d, ok := askDaemon()
			if !ok {
				return fmt.Errorf("cancelled")
			}
			daemon = d
		}
		fmt.Println("[4/4] Registering & starting Mihomo system service...")
		st, err := service.Install(cfg, service.InstallOptions{Daemon: daemon})
		if err != nil {
			return err
		}
		fmt.Printf("  [ok] Mihomo service running (%s)\n", st.Mode)
	case !svc.Running:
		fmt.Println("[4/4] Starting Mihomo service...")
		if err := service.Start(cfg); err != nil {
			return err
		}
		fmt.Println("  [ok] Mihomo service started")
	default:
		fmt.Println("[4/4] Mihomo service already running — hot-reloading config...")
		if err := mgr.ReloadMihomo(ctx); err != nil {
			fmt.Printf("  [warn] Hot-reload failed (%v), restarting service...\n", err)
			if err2 := service.Restart(cfg); err2 != nil {
				return err2
			}
		}
		fmt.Println("  [ok] Mihomo is up and running")
	}

	if t, err := mgr.GetQuickToggles(); err == nil && t.TUNEnabled {
		if svcs, err := sysproxy.SetTUNDNS("198.18.0.2"); err == nil && len(svcs) > 0 {
			fmt.Printf("  [ok] Set macOS DNS to 198.18.0.2 on %s\n", strings.Join(svcs, ", "))
		}
	}

	fmt.Printf("\nReady! Mihomo WebUI: %s\n", cfg.WebUIURL)
	return nil
}

func cmdStatus(ctx context.Context, mgr *manager.Manager) error {
	st, err := mgr.Status(ctx)
	if err != nil {
		return err
	}
	mihomoState := "offline"
	if st.MihomoOnline {
		mihomoState = fmt.Sprintf("online (%s)", st.MihomoVersion)
	} else if st.MihomoError != "" {
		mihomoState = fmt.Sprintf("offline (%s)", st.MihomoError)
	}
	active := st.ActiveProfile
	if active == "" {
		active = "(none)"
	}
	svc := service.GetStatus(st.Settings)
	svcDesc := "not installed"
	if svc.Installed {
		state := "stopped"
		if svc.Running {
			state = "running"
		}
		svcDesc = fmt.Sprintf("%s (%s, %s)", state, svc.Mode, svc.UnitPath)
	}
	fmt.Printf("Data Dir:       %s\n", st.DataDir)
	fmt.Printf("Active Profile: %s\n", active)
	fmt.Printf("Profiles:       %d\n", st.ProfileCount)
	fmt.Printf("Backups:        %d\n", st.BackupCount)
	fmt.Printf("Target Config:  %s (exists=%v)\n", st.TargetConfig, st.TargetExists)
	fmt.Printf("Mihomo Service: %s\n", svcDesc)
	fmt.Printf("Mihomo API:     %s\n", mihomoState)
	fmt.Printf("Mihomo WebUI:   %s\n", st.WebUIURL)
	return nil
}

func cmdShow(mgr *manager.Manager) error {
	_, raw, err := mgr.GetTargetConfig()
	if err != nil {
		return err
	}
	fmt.Print(string(raw))
	return nil
}

func cmdAdd(ctx context.Context, mgr *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	useNow := fs.Bool("use", false, "activate profile immediately after adding")
	pType := fs.String("type", "", "profile type: local or remote (auto-detected if omitted)")
	proxyMode := fs.String("proxy", "auto", "remote fetch proxy mode: auto, proxy, direct")
	ua := fs.String("ua", "", "custom User-Agent for remote fetch")
	interval := fs.Int("interval", 0, "auto-update interval in hours (for miko serve)")
	pos, err := parseFlagsMixed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 2 {
		return fmt.Errorf("usage: miko add <name> <url-or-file> [--use] [--proxy auto|proxy|direct] [--ua <ua>] [--interval <hours>]")
	}

	prof, applied, err := mgr.AddProfile(ctx, manager.AddProfileInput{
		Name:            pos[0],
		Type:            *pType,
		Source:          pos[1],
		ProxyMode:       *proxyMode,
		UserAgent:       *ua,
		AutoUpdateHours: *interval,
		Activate:        *useNow,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Added %s profile %q (%d bytes)\n", prof.Type, prof.Name, prof.Size)
	if applied != nil {
		printApplyResult(*applied)
	}
	return nil
}

func cmdList(mgr *manager.Manager) error {
	active, profiles, err := mgr.ListProfiles()
	if err != nil {
		return err
	}
	if len(profiles) == 0 {
		fmt.Println("No profiles yet. Add one with: miko add <name> <url-or-file>")
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ACTIVE\tNAME\tTYPE\tSIZE\tUPDATED\tSOURCE")
	for _, p := range profiles {
		mark := ""
		if p.Name == active {
			mark = "*"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%dB\t%s\t%s\n",
			mark, p.Name, p.Type, p.Size, p.UpdatedAt.Format("2006-01-02 15:04"), p.Source)
	}
	return tw.Flush()
}

func cmdUse(ctx context.Context, mgr *manager.Manager, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: miko use <name>")
	}
	res, err := mgr.UseProfile(ctx, args[0])
	if err != nil {
		return err
	}
	printApplyResult(res)
	return nil
}

func cmdSync(ctx context.Context, mgr *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	all := fs.Bool("all", false, "sync all remote profiles")
	pos, err := parseFlagsMixed(fs, args)
	if err != nil {
		return err
	}

	if *all {
		results, err := mgr.UpdateAllRemote(ctx)
		if err != nil {
			return err
		}
		if len(results) == 0 {
			fmt.Println("No remote profiles configured.")
			return nil
		}
		for _, r := range results {
			if r.Error != "" {
				fmt.Printf("[FAIL] %s: %s\n", r.Profile.Name, r.Error)
				continue
			}
			state := "unchanged"
			if r.Changed {
				state = "updated"
			}
			fmt.Printf("[OK]   %s (%s, %d bytes)\n", r.Profile.Name, state, r.Profile.Size)
			if r.Applied != nil {
				printApplyResult(*r.Applied)
			}
		}
		return nil
	}

	name := ""
	if len(pos) > 0 {
		name = pos[0]
	}
	res, err := mgr.UpdateProfile(ctx, name)
	if err != nil {
		return err
	}
	state := "unchanged"
	if res.Changed {
		state = "updated"
	}
	fmt.Printf("Profile %q %s (%d bytes)\n", res.Profile.Name, state, res.Profile.Size)
	if res.Applied != nil {
		printApplyResult(*res.Applied)
	}
	return nil
}

func cmdReplace(ctx context.Context, mgr *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("replace", flag.ContinueOnError)
	useNow := fs.Bool("use", false, "activate/apply after replacing")
	pType := fs.String("type", "", "profile type: local or remote")
	proxyMode := fs.String("proxy", "", "remote fetch proxy mode: auto, proxy, direct")
	ua := fs.String("ua", "", "custom User-Agent")
	interval := fs.Int("interval", -1, "auto-update interval in hours")
	pos, err := parseFlagsMixed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 2 {
		return fmt.Errorf("usage: miko replace <name> <url-or-file> [--use]")
	}

	var intervalPtr *int
	if *interval >= 0 {
		intervalPtr = interval
	}
	prof, applied, err := mgr.ReplaceProfile(ctx, manager.ReplaceProfileInput{
		Name:            pos[0],
		Type:            *pType,
		Source:          pos[1],
		ProxyMode:       *proxyMode,
		UserAgent:       *ua,
		AutoUpdateHours: intervalPtr,
		Apply:           *useNow,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Replaced profile %q (%s, %d bytes)\n", prof.Name, prof.Type, prof.Size)
	if applied != nil {
		printApplyResult(*applied)
	}
	return nil
}

func cmdRemove(mgr *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("rm", flag.ContinueOnError)
	force := fs.Bool("force", false, "force remove even if profile is active")
	pos, err := parseFlagsMixed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return fmt.Errorf("usage: miko rm <name> [--force]")
	}
	if err := mgr.RemoveProfile(pos[0], *force); err != nil {
		return err
	}
	fmt.Printf("Removed profile %q\n", pos[0])
	return nil
}

func cmdBackups(mgr *manager.Manager) error {
	backups, err := mgr.ListBackups()
	if err != nil {
		return err
	}
	if len(backups) == 0 {
		fmt.Println("No backups yet.")
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tPROFILE\tSIZE\tCREATED")
	for _, b := range backups {
		fmt.Fprintf(tw, "%s\t%s\t%dB\t%s\n", b.ID, b.ProfileName, b.Size, b.CreatedAt.Format("2006-01-02 15:04:05"))
	}
	return tw.Flush()
}

func cmdRollback(ctx context.Context, mgr *manager.Manager, args []string) error {
	id := ""
	if len(args) > 0 {
		id = args[0]
	}
	res, err := mgr.Rollback(ctx, id)
	if err != nil {
		return err
	}
	printApplyResult(res)
	return nil
}

func cmdOverride(ctx context.Context, mgr *manager.Manager, args []string) error {
	sub := "show"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "show":
		raw, err := mgr.GetOverride()
		if err != nil {
			return err
		}
		if len(raw) == 0 {
			fmt.Printf("(empty — file: %s)\n", mgr.Store.OverridePath())
			return nil
		}
		fmt.Print(string(raw))
		return nil
	case "set":
		fs := flag.NewFlagSet("override set", flag.ContinueOnError)
		applyNow := fs.Bool("apply", true, "re-apply active profile immediately")
		pos, err := parseFlagsMixed(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return fmt.Errorf("usage: miko override set <yaml-file> [--apply=true|false]")
		}
		raw, err := os.ReadFile(config.ExpandPath(pos[0]))
		if err != nil {
			return err
		}
		applied, err := mgr.SaveOverride(ctx, raw, *applyNow)
		if err != nil {
			return err
		}
		fmt.Printf("Saved override to %s\n", mgr.Store.OverridePath())
		if applied != nil {
			printApplyResult(*applied)
		}
		return nil
	case "clear":
		applied, err := mgr.SaveOverride(ctx, nil, false)
		if err != nil {
			return err
		}
		fmt.Println("Cleared override.yaml")
		if applied != nil {
			printApplyResult(*applied)
		}
		return nil
	default:
		return fmt.Errorf("usage: miko override [show | set <file> | clear]")
	}
}

func cmdTUN(ctx context.Context, mgr *manager.Manager, args []string) error {
	if len(args) == 0 || args[0] == "status" {
		t, err := mgr.GetQuickToggles()
		if err != nil {
			return err
		}
		fmt.Printf("TUN mode: %s\n", onOff(t.TUNEnabled))
		return nil
	}
	var val bool
	switch strings.ToLower(args[0]) {
	case "on", "true", "enable", "1":
		val = true
	case "off", "false", "disable", "0":
		val = false
	default:
		return fmt.Errorf("usage: miko tun [on | off | status]")
	}
	res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{TUNEnabled: &val})
	if err != nil {
		return err
	}
	fmt.Printf("TUN mode -> %s\n", onOff(res.Toggles.TUNEnabled))
	if res.Applied != nil {
		printApplyResult(*res.Applied)
	}
	return nil
}

func cmdSysProxy(ctx context.Context, mgr *manager.Manager, args []string) error {
	if len(args) == 0 || args[0] == "status" {
		t, err := mgr.GetQuickToggles()
		if err != nil {
			return err
		}
		if !t.SystemProxy.Supported {
			fmt.Println("System proxy: unsupported on this OS")
			return nil
		}
		fmt.Printf("System proxy (%s): %s", t.SystemProxy.Service, onOff(t.SystemProxy.Enabled))
		if t.SystemProxy.Enabled && t.SystemProxy.Host != "" {
			fmt.Printf(" (%s:%d)", t.SystemProxy.Host, t.SystemProxy.Port)
		}
		fmt.Println()
		return nil
	}
	var val bool
	switch strings.ToLower(args[0]) {
	case "on", "true", "enable", "1":
		val = true
	case "off", "false", "disable", "0":
		val = false
	default:
		return fmt.Errorf("usage: miko sysproxy [on | off | status]")
	}
	res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{SystemProxy: &val})
	if err != nil {
		return err
	}
	fmt.Printf("System proxy (%s) -> %s\n", res.Toggles.SystemProxy.Service, onOff(res.Toggles.SystemProxy.Enabled))
	return nil
}

func onOff(b bool) string {
	if b {
		return "ON"
	}
	return "OFF"
}

func cmdConfig(mgr *manager.Manager, args []string) error {
	sub := "show"
	if len(args) > 0 {
		sub = args[0]
	}
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	switch sub {
	case "show":
		data, _ := json.MarshalIndent(cfg, "", "  ")
		fmt.Println(string(data))
		return nil
	case "set":
		if len(args) < 3 {
			return fmt.Errorf("usage: miko config set <key> <value>")
		}
		key, val := args[1], args[2]
		switch key {
		case "mihomo_binary":
			cfg.MihomoBinary = val
		case "work_dir":
			cfg.WorkDir = val
		case "target_config":
			cfg.TargetConfig = val
		case "api_url":
			cfg.APIURL = val
		case "secret":
			cfg.Secret = val
		case "webui_url":
			cfg.WebUIURL = val
		case "listen_addr":
			cfg.ListenAddr = val
		case "proxy_url":
			cfg.ProxyURL = val
		case "user_agent":
			cfg.UserAgent = val
		case "max_backups":
			n, err := strconv.Atoi(val)
			if err != nil {
				return fmt.Errorf("max_backups must be an integer")
			}
			cfg.MaxBackups = n
		case "validate_on_apply":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return fmt.Errorf("validate_on_apply must be true or false")
			}
			cfg.ValidateOnApply = b
		case "reload_on_apply":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return fmt.Errorf("reload_on_apply must be true or false")
			}
			cfg.ReloadOnApply = b
		default:
			return fmt.Errorf("unknown setting key %q", key)
		}
		if _, err := mgr.SaveSettings(cfg); err != nil {
			return err
		}
		fmt.Printf("Updated %s = %s\n", key, val)
		return nil
	default:
		return fmt.Errorf("usage: miko config [show | set <key> <value>]")
	}
}

func cmdCore(ctx context.Context, mgr *manager.Manager, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: miko core <install [--path <bin>] | install-ui>")
	}
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("core install", flag.ContinueOnError)
		path := fs.String("path", service.ResolveBinaryPath(cfg.MihomoBinary), "target install path for mihomo binary")
		if _, err := parseFlagsMixed(fs, args[1:]); err != nil {
			return err
		}
		tag, installedPath, err := service.InstallCore(ctx, *path, cfg.ProxyURL)
		if err != nil {
			return err
		}
		if cfg.MihomoBinary != installedPath {
			cfg.MihomoBinary = installedPath
			_, _ = mgr.SaveSettings(cfg)
		}
		fmt.Printf("Installed Mihomo %s -> %s\n", tag, installedPath)
		if st := service.GetStatus(cfg); st.Installed && st.Running {
			fmt.Println("Restarting Mihomo service to load new core...")
			if err := service.Restart(cfg); err != nil {
				fmt.Printf("  [warn] failed to restart Mihomo service: %v\n", err)
			} else {
				time.Sleep(600 * time.Millisecond)
				fmt.Println("  [ok] Mihomo service restarted")
			}
		}
		return nil
	case "install-ui":
		uiDir, err := service.InstallWebUI(ctx, cfg.WorkDir, cfg.ProxyURL)
		if err != nil {
			return err
		}
		fmt.Printf("Installed Zashboard WebUI -> %s\n", uiDir)
		fmt.Printf("Tip: set `external-ui: ui` in your config or override.yaml to serve it at %s\n", cfg.WebUIURL)
		return nil
	default:
		return fmt.Errorf("unknown core subcommand %q (expected: install, install-ui)", args[0])
	}
}

func cmdService(mgr *manager.Manager, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: miko service <install [--daemon] | uninstall | start | stop | restart | status | logs>")
	}
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("service install", flag.ContinueOnError)
		daemon := fs.Bool("daemon", false, "macOS: install as root LaunchDaemon (required for TUN mode)")
		if _, err := parseFlagsMixed(fs, args[1:]); err != nil {
			return err
		}
		st, err := service.Install(cfg, service.InstallOptions{Daemon: *daemon})
		if err != nil {
			return err
		}
		fmt.Printf("Installed & started Mihomo service (%s): %s\n", st.Mode, st.UnitPath)
		return nil
	case "uninstall":
		if err := service.Uninstall(cfg); err != nil {
			return err
		}
		if svcs, err := sysproxy.ResetDNS(); err == nil && len(svcs) > 0 {
			fmt.Printf("Restored macOS DNS (DHCP) on %s.\n", strings.Join(svcs, ", "))
		}
		fmt.Println("Uninstalled Mihomo service.")
		return nil
	case "start":
		if err := service.Start(cfg); err != nil {
			return err
		}
		if t, err := mgr.GetQuickToggles(); err == nil && t.TUNEnabled {
			if svcs, err := sysproxy.SetTUNDNS("198.18.0.2"); err == nil && len(svcs) > 0 {
				fmt.Printf("Set macOS DNS to 198.18.0.2 on %s.\n", strings.Join(svcs, ", "))
			}
		}
		fmt.Println("Started Mihomo service.")
		return nil
	case "stop":
		if err := service.Stop(cfg); err != nil {
			return err
		}
		if svcs, err := sysproxy.ResetDNS(); err == nil && len(svcs) > 0 {
			fmt.Printf("Restored macOS DNS (DHCP) on %s.\n", strings.Join(svcs, ", "))
		}
		fmt.Println("Stopped Mihomo service.")
		return nil
	case "restart":
		if err := service.Restart(cfg); err != nil {
			return err
		}
		fmt.Println("Restarted Mihomo service.")
		return nil
	case "status":
		st := service.GetStatus(cfg)
		if !st.Installed {
			fmt.Println("Mihomo service: not installed (run `miko service install`)")
			return nil
		}
		fmt.Printf("Mode:      %s\n", st.Mode)
		fmt.Printf("Running:   %v (%s)\n", st.Running, st.Detail)
		fmt.Printf("Unit:      %s\n", st.UnitPath)
		fmt.Printf("Log:       %s\n", st.LogPath)
		return nil
	case "logs":
		fs := flag.NewFlagSet("service logs", flag.ContinueOnError)
		lines := fs.Int("n", 40, "number of log lines to display")
		if _, err := parseFlagsMixed(fs, args[1:]); err != nil {
			return err
		}
		out, err := service.TailLogs(cfg, *lines)
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	default:
		return fmt.Errorf("unknown service subcommand %q", args[0])
	}
}

func cmdReload(ctx context.Context, mgr *manager.Manager) error {
	if err := mgr.ReloadMihomo(ctx); err != nil {
		return err
	}
	fmt.Println("Mihomo hot-reloaded successfully.")
	return nil
}

func cmdScripts(mgr *manager.Manager) error {
	outDir, files, err := scripts.ExportRaycast(mgr.Store.Root)
	if err != nil {
		return err
	}
	fmt.Printf("Exported %d Tinycast/Raycast scripts to %s:\n", len(files), outDir)
	for _, f := range files {
		fmt.Printf("  - %s\n", f)
	}
	fmt.Printf("\nImport %s in Tinycast (Import Raycast Scripts) or Raycast (Script Commands).\n", outDir)
	return nil
}

func cmdSelfUpdate(ctx context.Context, mgr *manager.Manager) error {
	_, err := selfUpdate(ctx, mgr, false)
	return err
}

func selfUpdate(ctx context.Context, mgr *manager.Manager, inPlaceRestart bool) (bool, error) {
	cfg, err := mgr.GetSettings()
	if err != nil {
		return false, err
	}
	tag, updated, err := service.SelfUpdateMiko(ctx, Version, cfg.ProxyURL)
	if err != nil {
		return false, err
	}
	if !updated {
		fmt.Printf("miko is already up to date (%s).\n", tag)
		return false, nil
	}
	fmt.Printf("Updated miko to %s!\n", tag)
	if wst := service.GetWebUIStatus(mgr.Store.Root); wst.Installed && wst.Running {
		fmt.Println("Restarting Miko Web UI background service...")
		if _, err := service.InstallWebUIService(mgr.Store.Root, cfg.ListenAddr); err != nil {
			fmt.Printf("  [warn] failed to restart Web UI service: %v\n", err)
		} else {
			fmt.Println("  [ok] Miko Web UI service restarted")
		}
	}
	if inPlaceRestart {
		fmt.Println("Reloading miko...")
		if err := reexecSelf(); err != nil {
			fmt.Println("Please re-run `miko` to use the new version.")
		}
	} else {
		fmt.Println("Run `miko version` to verify the new version.")
	}
	return true, nil
}

func cmdUninstall(mgr *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	purge := fs.Bool("purge", false, "also remove miko data directory (~/.miko)")
	keepService := fs.Bool("keep-service", false, "do not uninstall the Mihomo system service")
	if _, err := parseFlagsMixed(fs, args); err != nil {
		return err
	}
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	if !*keepService {
		if sp := sysproxy.GetStatus(); sp.Supported && sp.Enabled {
			if _, err := sysproxy.Disable(); err == nil {
				fmt.Printf("Disabled macOS system proxy (%s).\n", sp.Service)
			}
		}
		if svcs, err := sysproxy.ResetDNS(); err == nil && len(svcs) > 0 {
			fmt.Printf("Restored macOS DNS (DHCP) on %s.\n", strings.Join(svcs, ", "))
		}
		if wst := service.GetWebUIStatus(mgr.Store.Root); wst.Installed {
			if err := service.UninstallWebUIService(mgr.Store.Root); err == nil {
				fmt.Println("Uninstalled Miko Web UI background service.")
			}
		}
		if st := service.GetStatus(cfg); st.Installed {
			if err := service.Uninstall(cfg); err != nil {
				fmt.Printf("[warn] failed to uninstall Mihomo service: %v\n", err)
			} else {
				fmt.Println("Uninstalled Mihomo system service.")
			}
		}
	}
	if *purge {
		if err := service.RemoveDirWithSudoFallback(mgr.Store.Root); err != nil {
			fmt.Printf("[warn] failed to remove data dir %s: %v\n", mgr.Store.Root, err)
		} else {
			fmt.Printf("Removed data directory %s\n", mgr.Store.Root)
		}
	}
	removedBin, err := service.UninstallMikoBinary()
	if err != nil {
		return err
	}
	fmt.Printf("Removed miko binary %s\n", removedBin)
	return nil
}

func cmdServe(mgr *manager.Manager, args []string) error {
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", cfg.ListenAddr, "listen address for Web UI")
	cfgSrc := fs.String("config", "", "optional remote URL or local YAML file to apply before starting")
	profName := fs.String("name", "default", "profile name used with --config")
	daemon := fs.Bool("daemon", false, "install and run Web UI as a background auto-start service")
	restartDaemon := fs.Bool("restart", false, "restart the background Web UI service")
	stopDaemon := fs.Bool("stop", false, "stop and remove the background Web UI service")
	if _, err := parseFlagsMixed(fs, args); err != nil {
		return err
	}

	if *stopDaemon {
		if err := service.UninstallWebUIService(mgr.Store.Root); err != nil {
			return err
		}
		fmt.Println("Stopped & removed Miko Web UI background service.")
		return nil
	}

	if *restartDaemon {
		st, err := service.RestartWebUIService(mgr.Store.Root, *addr)
		if err != nil {
			return err
		}
		fmt.Printf("Restarted Miko Web UI background service (%s): http://%s\n", st.Mode, *addr)
		return nil
	}

	if strings.TrimSpace(*cfgSrc) != "" {
		ctx := context.Background()
		_, profiles, err := mgr.ListProfiles()
		if err != nil {
			return err
		}
		exists := false
		for _, p := range profiles {
			if p.Name == *profName {
				exists = true
				break
			}
		}
		if exists {
			_, applied, err := mgr.ReplaceProfile(ctx, manager.ReplaceProfileInput{
				Name:   *profName,
				Source: *cfgSrc,
				Apply:  true,
			})
			if err != nil {
				return err
			}
			if applied != nil {
				printApplyResult(*applied)
			}
		} else {
			_, applied, err := mgr.AddProfile(ctx, manager.AddProfileInput{
				Name:     *profName,
				Source:   *cfgSrc,
				Activate: true,
			})
			if err != nil {
				return err
			}
			if applied != nil {
				printApplyResult(*applied)
			}
		}
	}

	if *daemon {
		st, err := service.InstallWebUIService(mgr.Store.Root, *addr)
		if err != nil {
			return err
		}
		fmt.Printf("Miko Web UI is now running in background (%s): http://%s\n", st.Mode, *addr)
		return nil
	}

	srv, err := server.New(mgr, Version)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.ListenAndServe(ctx, *addr)
}

func printApplyResult(res manager.ApplyResult) {
	fmt.Printf("Applied %q -> %s\n", res.ProfileName, res.TargetConfig)
	if res.Validated {
		fmt.Println("  [ok] mihomo -t validation passed")
	}
	if res.BackupID != "" {
		fmt.Printf("  [ok] previous config backed up as %s\n", res.BackupID)
	}
	if res.Reloaded {
		fmt.Println("  [ok] mihomo hot-reloaded")
	} else if res.ReloadWarning != "" {
		fmt.Printf("  [warn] target config written, but hot-reload failed: %s\n", res.ReloadWarning)
	}
}

// parseFlagsMixed allows flags to appear before or after positional arguments.
func parseFlagsMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs []string
	var posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flagArgs = append(flagArgs, a)
			if !strings.Contains(a, "=") {
				name := strings.TrimLeft(a, "-")
				if f := fs.Lookup(name); f != nil {
					if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
						continue
					}
					if i+1 < len(args) {
						i++
						flagArgs = append(flagArgs, args[i])
					}
				}
			}
		} else {
			posArgs = append(posArgs, a)
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	return append(posArgs, fs.Args()...), nil
}

func printUsage() {
	fmt.Print(`miko - Lightweight configuration manager for Mihomo bare core

Usage:
  miko                                Launch interactive control menu
  miko [--home <dir>] <command> [arguments]

Commands:
  start [--config <url|file>]         One-step setup & start (core + WebUI + config + service)
  init                                Initialize miko data directory & settings
  status                              Show miko & mihomo runtime status
  show                                Print the active merged config.yaml running in Mihomo
  add <name> <url|file> [--use]       Add a remote or local profile
  list (ls)                           List all profiles
  use <name>                          Apply profile (merge -> validate -> backup -> reload)
  sync [name | --all]                 Sync remote profile(s) or re-import local source
  replace <name> <url|file> [--use]   Replace an existing profile's source/content
  rm <name> [--force]                 Remove a profile
  backups                             List config backups
  rollback [backup-id]                Restore latest or specific backup
  override [show | set <file> | clear]
                                      Manage local override.yaml merged on apply
  tun [on | off | status]             Toggle Mihomo TUN mode via override.yaml
  sysproxy [on | off | status]        Toggle macOS system proxy (networksetup)
  config [show | set <key> <value>]   View or edit miko settings
  core <install | install-ui>         Install/upgrade Mihomo binary or Zashboard WebUI
  service <install|uninstall|start|stop|restart|status|logs>
                                      Manage Mihomo system service (launchd / systemd)
  reload                              Trigger mihomo API hot-reload
  serve [--addr 127.0.0.1:9099] [--daemon | --restart | --stop] [--config <url|file>]
                                      Start embedded Web UI (foreground or background service)
  scripts                             Export Tinycast / Raycast shortcut scripts to ~/.miko/scripts
  update                              Update miko to the latest GitHub release
  uninstall [--purge] [--keep-service]
                                      Uninstall miko binary (and optionally service/data)
  version                             Show miko version
`)
}
