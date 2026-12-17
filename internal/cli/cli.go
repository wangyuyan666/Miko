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

	"github.com/wangyuyan666/Miko/internal/config"
	"github.com/wangyuyan666/Miko/internal/manager"
	"github.com/wangyuyan666/Miko/internal/server"
)

var Version = "0.1.0"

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
	case "status":
		return cmdStatus(ctx, mgr)
	case "add":
		return cmdAdd(ctx, mgr, subArgs)
	case "list", "ls":
		return cmdList(mgr)
	case "use":
		return cmdUse(ctx, mgr, subArgs)
	case "update":
		return cmdUpdate(ctx, mgr, subArgs)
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
	case "config":
		return cmdConfig(mgr, subArgs)
	case "reload":
		return cmdReload(ctx, mgr)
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
	fmt.Printf("Data Dir:       %s\n", st.DataDir)
	fmt.Printf("Active Profile: %s\n", active)
	fmt.Printf("Profiles:       %d\n", st.ProfileCount)
	fmt.Printf("Backups:        %d\n", st.BackupCount)
	fmt.Printf("Target Config:  %s (exists=%v)\n", st.TargetConfig, st.TargetExists)
	fmt.Printf("Mihomo Status:  %s\n", mihomoState)
	fmt.Printf("Mihomo WebUI:   %s\n", st.WebUIURL)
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

func cmdUpdate(ctx context.Context, mgr *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	all := fs.Bool("all", false, "update all remote profiles")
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

func cmdReload(ctx context.Context, mgr *manager.Manager) error {
	if err := mgr.ReloadMihomo(ctx); err != nil {
		return err
	}
	fmt.Println("Mihomo hot-reloaded successfully.")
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
	if _, err := parseFlagsMixed(fs, args); err != nil {
		return err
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

	srv, err := server.New(mgr)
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
  init                                Initialize miko data directory & settings
  status                              Show miko & mihomo runtime status
  add <name> <url|file> [--use]       Add a remote or local profile
  list (ls)                           List all profiles
  use <name>                          Apply profile (merge -> validate -> backup -> reload)
  update [name | --all]               Update remote profile(s) or re-import local source
  replace <name> <url|file> [--use]   Replace an existing profile's source/content
  rm <name> [--force]                 Remove a profile
  backups                             List config backups
  rollback [backup-id]                Restore latest or specific backup
  override [show | set <file> | clear]
                                      Manage local override.yaml merged on apply
  config [show | set <key> <value>]   View or edit miko settings
  reload                              Trigger mihomo API hot-reload
  serve [--addr 127.0.0.1:9099] [--config <url|file>]
                                      Start embedded Web UI + auto-updater
  version                             Show miko version
`)
}
