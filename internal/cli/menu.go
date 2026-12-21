package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/wangyuyan666/Miko/internal/manager"
	"github.com/wangyuyan666/Miko/internal/service"
	"github.com/wangyuyan666/Miko/internal/store"
)

// runInteractiveMenu launches the interactive numbered menu when `miko` is invoked with no subcommand.
func runInteractiveMenu(ctx context.Context, mgr *manager.Manager) error {
	reader := bufio.NewReader(os.Stdin)

	for {
		st, err := mgr.Status(ctx)
		if err != nil {
			return err
		}

		mihomoStatus := dotStatus(false, "offline")
		if st.MihomoOnline {
			mihomoStatus = dotStatus(true, "online "+cDim("("+st.MihomoVersion+")"))
		}
		svc := service.GetStatus(st.Settings)
		svcStatus := dotStatus(false, "not installed")
		if svc.Installed {
			if svc.Running {
				svcStatus = dotStatus(true, "running "+cDim("("+svc.Mode+")"))
			} else {
				svcStatus = cYellow("● ") + "stopped " + cDim("("+svc.Mode+")")
			}
		}
		active := st.ActiveProfile
		if active == "" {
			active = cDim("none")
		} else {
			active = cCyan(active)
		}

		toggles, _ := mgr.GetQuickToggles()
		tunBadge := badgeOnOff(toggles.TUNEnabled)
		spBadge := cDim("n/a")
		if toggles.SystemProxy.Supported {
			spBadge = badgeOnOff(toggles.SystemProxy.Enabled)
		}

		printBox(62, []string{
			fmt.Sprintf("%s %s   %s %s", cCyanB("miko"), cDim(Version), cDim("Mihomo:"), mihomoStatus),
			fmt.Sprintf("%s %s   %s %s", cDim("Service:"), svcStatus, cDim("Profile:"), active),
			fmt.Sprintf("%s %s   %s %s   %s %s", cDim("TUN:"), tunBadge, cDim("SysProxy:"), spBadge, cDim("Mode:"), cBold(toggles.Mode)),
		})
		fmt.Println()
		printMenuItem("1", "Start Mihomo", "1-step setup: core + WebUI + config + start")
		printMenuItem("2", "Stop / Restart", "restart / hot-reload / stop")
		printMenuItem("3", "Profiles", "add / switch / sync / replace / rollback")
		printMenuItem("4", "Web UI", "launch miko Web panel")
		printMenuItem("5", "Settings", "toggles / overrides / paths / logs / core")
		printMenuItem("6", "Update / Uninstall", "update or remove miko")
		printMenuItem("0", "Exit", "")
		fmt.Println()
		printDivider(62)

		choice, ok := promptLine(reader, cCyanB("› ")+"Select [0-6]: ")
		if !ok {
			fmt.Println()
			return nil
		}

		var actionErr error
		switch choice {
		case "0", "q", "exit":
			fmt.Println("Bye!")
			return nil
		case "1":
			actionErr = menuSmartStart(ctx, mgr, reader)
		case "2":
			actionErr = menuStopRestartSubmenu(ctx, mgr, reader)
		case "3":
			actionErr = menuProfileSubmenu(ctx, mgr, reader)
		case "4":
			actionErr = menuServe(mgr, reader)
		case "5":
			actionErr = menuSettingsSubmenu(ctx, mgr, reader)
		case "6":
			uninstalled, err := menuUpdateUninstallSubmenu(ctx, mgr, reader)
			if err != nil {
				actionErr = err
			} else if uninstalled {
				return nil
			}
		case "":
			continue
		default:
			fmt.Printf("Invalid option: %q\n", choice)
			continue
		}

		if actionErr != nil {
			printErr(actionErr)
		}
	}
}

func menuSmartStart(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}

	var cfgSrc string
	active, _, _ := mgr.ListProfiles()
	if _, err := os.Stat(cfg.TargetConfig); err != nil && active == "" {
		src, ok := promptLine(r, "No config yet — enter remote URL or local YAML path (blank to cancel): ")
		if !ok || src == "" {
			return fmt.Errorf("cancelled")
		}
		cfgSrc = src
	}

	var askDaemon func() (bool, bool)
	if runtime.GOOS == "darwin" {
		askDaemon = func() (bool, bool) {
			ans, ok := promptDefault(r, "Install as root LaunchDaemon (required for TUN mode)? [Y/n]", "Y")
			if !ok {
				return false, false
			}
			return !strings.EqualFold(ans, "n") && !strings.EqualFold(ans, "no"), true
		}
	}

	return smartStart(ctx, mgr, cfgSrc, "default", true, askDaemon)
}

func menuStopRestartSubmenu(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	printSubHeader("Stop / Restart Mihomo", "")
	printMenuItem("1", "Restart service", "restart background Mihomo service")
	printMenuItem("2", "Hot-reload config", "reload config via REST API")
	printMenuItem("3", "Stop service", "stop background Mihomo service")
	printMenuItem("0", "Back", "")
	printDivider(58)
	choice, ok := promptLine(r, cCyanB("› ")+"Select [0-3]: ")
	if !ok || choice == "" || choice == "0" {
		return nil
	}
	switch choice {
	case "1":
		return cmdService(mgr, []string{"restart"})
	case "2":
		return cmdReload(ctx, mgr)
	case "3":
		return cmdService(mgr, []string{"stop"})
	default:
		return fmt.Errorf("invalid option %q", choice)
	}
}

func menuProfileSubmenu(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	for {
		active, profiles, err := mgr.ListProfiles()
		if err != nil {
			return err
		}
		if active == "" {
			active = "none"
		}

		printSubHeader("Profiles", fmt.Sprintf("Profile: %s · Total: %d", active, len(profiles)))
		printMenuItem("1", "Add profile", "remote URL or local YAML file")
		printMenuItem("2", "Switch profile", "activate a stored profile")
		printMenuItem("3", "Sync profile", "refresh active / specific / all remote")
		printMenuItem("4", "Replace profile", "change source URL or file")
		printMenuItem("5", "List profiles", "view all stored profiles")
		printMenuItem("6", "Remove profile", "delete a stored profile")
		printMenuItem("7", "Rollback config", "restore from automatic backup")
		printMenuItem("0", "Back", "")
		printDivider(58)

		choice, ok := promptLine(r, cCyanB("› ")+"Select [0-7]: ")
		if !ok || choice == "0" || choice == "b" || choice == "back" {
			return nil
		}

		var actionErr error
		switch choice {
		case "1":
			actionErr = menuAddProfile(ctx, mgr, r)
		case "2":
			actionErr = menuSwitchProfile(ctx, mgr, r)
		case "3":
			actionErr = menuUpdateProfile(ctx, mgr, r)
		case "4":
			actionErr = menuReplaceProfile(ctx, mgr, r)
		case "5":
			actionErr = cmdList(mgr)
		case "6":
			actionErr = menuRemoveProfile(mgr, r)
		case "7":
			actionErr = menuRollback(ctx, mgr, r)
		case "":
			continue
		default:
			fmt.Printf("Invalid option: %q\n", choice)
			continue
		}

		if actionErr != nil {
			printErr(actionErr)
		}
	}
}

func menuSettingsSubmenu(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	for {
		printSubHeader("Settings & Advanced", "")
		printMenuItem("1", "Quick toggles & overrides", "TUN / System Proxy / LAN / IPv6 / Mode")
		printMenuItem("2", "miko settings", "paths / API / secret / proxy")
		printMenuItem("3", "Show full status", "inspect miko & Mihomo state")
		printMenuItem("4", "View Mihomo logs", "tail recent service logs")
		printMenuItem("5", "Upgrade Mihomo core", "download latest official binary")
		printMenuItem("6", "Upgrade Zashboard UI", "download latest WebUI assets")
		printMenuItem("7", "Uninstall service", "remove launchd / systemd service")
		printMenuItem("0", "Back", "")
		printDivider(58)

		choice, ok := promptLine(r, cCyanB("› ")+"Select [0-7]: ")
		if !ok || choice == "0" || choice == "b" || choice == "back" {
			return nil
		}

		var actionErr error
		switch choice {
		case "1":
			actionErr = menuOverride(ctx, mgr, r)
		case "2":
			actionErr = menuSettings(mgr, r)
		case "3":
			actionErr = cmdStatus(ctx, mgr)
		case "4":
			actionErr = cmdService(mgr, []string{"logs", "-n", "40"})
		case "5":
			cfg, err := mgr.GetSettings()
			if err != nil {
				actionErr = err
				break
			}
			defPath := service.ResolveBinaryPath(cfg.MihomoBinary)
			targetPath, ok := promptDefault(r, "Install path for mihomo binary", defPath)
			if !ok {
				continue
			}
			actionErr = cmdCore(ctx, mgr, []string{"install", "--path", targetPath})
		case "6":
			actionErr = cmdCore(ctx, mgr, []string{"install-ui"})
		case "7":
			confirm, ok := promptDefault(r, "Confirm uninstall Mihomo system service? [y/N]", "N")
			if !ok || (!strings.EqualFold(confirm, "y") && !strings.EqualFold(confirm, "yes")) {
				fmt.Println("Cancelled.")
				continue
			}
			actionErr = cmdService(mgr, []string{"uninstall"})
		case "":
			continue
		default:
			fmt.Printf("Invalid option: %q\n", choice)
			continue
		}

		if actionErr != nil {
			printErr(actionErr)
		}
	}
}

func menuUpdateUninstallSubmenu(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) (bool, error) {
	printSubHeader("Update / Uninstall", "")
	printMenuItem("1", "Update", "update miko from GitHub Releases")
	printMenuItem("2", "Uninstall", "remove miko binary (and optional data)")
	printMenuItem("0", "Back", "")
	printDivider(58)
	choice, ok := promptLine(r, cCyanB("› ")+"Select [0-2]: ")
	if !ok || choice == "" || choice == "0" {
		return false, nil
	}
	switch choice {
	case "1":
		_, err := selfUpdate(ctx, mgr, true)
		return false, err
	case "2":
		return menuUninstall(mgr, r)
	default:
		return false, fmt.Errorf("invalid option %q", choice)
	}
}

func menuAddProfile(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	name, ok := promptLine(r, "Profile name (e.g. main): ")
	if !ok || name == "" {
		return fmt.Errorf("cancelled")
	}
	src, ok := promptLine(r, "Remote URL or local YAML path: ")
	if !ok || src == "" {
		return fmt.Errorf("cancelled")
	}
	proxyMode, ok := promptDefault(r, "Proxy mode [auto/proxy/direct]", "auto")
	if !ok {
		return fmt.Errorf("cancelled")
	}
	intervalStr, ok := promptDefault(r, "Auto-update interval in hours (0 to disable)", "0")
	if !ok {
		return fmt.Errorf("cancelled")
	}
	interval, _ := strconv.Atoi(intervalStr)

	activateStr, ok := promptDefault(r, "Activate immediately? [Y/n]", "Y")
	if !ok {
		return fmt.Errorf("cancelled")
	}
	activate := !strings.EqualFold(activateStr, "n") && !strings.EqualFold(activateStr, "no")

	prof, applied, err := mgr.AddProfile(ctx, manager.AddProfileInput{
		Name:            name,
		Source:          src,
		ProxyMode:       proxyMode,
		AutoUpdateHours: interval,
		Activate:        activate,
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

func menuSwitchProfile(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	active, profiles, err := mgr.ListProfiles()
	if err != nil {
		return err
	}
	if len(profiles) == 0 {
		fmt.Println("No profiles available. Add one first (option 1).")
		return nil
	}
	for i, p := range profiles {
		mark := " "
		if p.Name == active {
			mark = "*"
		}
		fmt.Printf("  %d. [%s] %s (%s)\n", i+1, mark, p.Name, p.Type)
	}
	sel, ok := promptLine(r, "Enter profile number or name (blank to cancel): ")
	if !ok || sel == "" {
		return nil
	}
	name := resolveProfileSelection(sel, profiles)
	res, err := mgr.UseProfile(ctx, name)
	if err != nil {
		return err
	}
	printApplyResult(res)
	return nil
}

func menuUpdateProfile(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	fmt.Println("  1. Update active profile")
	fmt.Println("  2. Update all remote profiles")
	fmt.Println("  3. Update a specific profile")
	sub, ok := promptDefault(r, "Choose [1-3]", "1")
	if !ok {
		return nil
	}
	switch sub {
	case "1":
		return cmdSync(ctx, mgr, nil)
	case "2":
		return cmdSync(ctx, mgr, []string{"--all"})
	case "3":
		_, profiles, err := mgr.ListProfiles()
		if err != nil {
			return err
		}
		if len(profiles) == 0 {
			fmt.Println("No profiles available.")
			return nil
		}
		for i, p := range profiles {
			fmt.Printf("  %d. %s (%s)\n", i+1, p.Name, p.Type)
		}
		sel, ok := promptLine(r, "Enter profile number or name: ")
		if !ok || sel == "" {
			return nil
		}
		return cmdSync(ctx, mgr, []string{resolveProfileSelection(sel, profiles)})
	default:
		return fmt.Errorf("invalid selection %q", sub)
	}
}

func menuReplaceProfile(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	_, profiles, err := mgr.ListProfiles()
	if err != nil {
		return err
	}
	if len(profiles) == 0 {
		fmt.Println("No profiles available.")
		return nil
	}
	for i, p := range profiles {
		fmt.Printf("  %d. %s (%s) — %s\n", i+1, p.Name, p.Type, p.Source)
	}
	sel, ok := promptLine(r, "Select profile number or name to replace: ")
	if !ok || sel == "" {
		return nil
	}
	name := resolveProfileSelection(sel, profiles)
	src, ok := promptLine(r, "New remote URL or local file path: ")
	if !ok || src == "" {
		return nil
	}
	applyStr, ok := promptDefault(r, "Apply immediately? [Y/n]", "Y")
	if !ok {
		return nil
	}
	applyNow := !strings.EqualFold(applyStr, "n") && !strings.EqualFold(applyStr, "no")

	prof, applied, err := mgr.ReplaceProfile(ctx, manager.ReplaceProfileInput{
		Name:   name,
		Source: src,
		Apply:  applyNow,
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

func menuRemoveProfile(mgr *manager.Manager, r *bufio.Reader) error {
	active, profiles, err := mgr.ListProfiles()
	if err != nil {
		return err
	}
	if len(profiles) == 0 {
		fmt.Println("No profiles available.")
		return nil
	}
	for i, p := range profiles {
		mark := " "
		if p.Name == active {
			mark = "*"
		}
		fmt.Printf("  %d. [%s] %s (%s)\n", i+1, mark, p.Name, p.Type)
	}
	sel, ok := promptLine(r, "Select profile number or name to remove: ")
	if !ok || sel == "" {
		return nil
	}
	name := resolveProfileSelection(sel, profiles)
	confirm, ok := promptDefault(r, fmt.Sprintf("Confirm delete %q? [y/N]", name), "N")
	if !ok || (!strings.EqualFold(confirm, "y") && !strings.EqualFold(confirm, "yes")) {
		fmt.Println("Cancelled.")
		return nil
	}
	if err := mgr.RemoveProfile(name, name == active); err != nil {
		return err
	}
	fmt.Printf("Removed profile %q\n", name)
	return nil
}

func menuRollback(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	backups, err := mgr.ListBackups()
	if err != nil {
		return err
	}
	if len(backups) == 0 {
		fmt.Println("No backups available.")
		return nil
	}
	for i, b := range backups {
		fmt.Printf("  %d. %s (%s, %dB)\n", i+1, b.ID, b.ProfileName, b.Size)
	}
	sel, ok := promptDefault(r, "Enter backup number to restore (blank/1 for latest, 0 to cancel)", "1")
	if !ok || sel == "0" {
		return nil
	}
	idx, err := strconv.Atoi(sel)
	if err != nil || idx < 1 || idx > len(backups) {
		return fmt.Errorf("invalid backup selection %q", sel)
	}
	res, err := mgr.Rollback(ctx, backups[idx-1].ID)
	if err != nil {
		return err
	}
	printApplyResult(res)
	return nil
}

func menuOverride(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	for {
		t, err := mgr.GetQuickToggles()
		if err != nil {
			return err
		}
		spLabel := cDim("unsupported")
		if t.SystemProxy.Supported {
			spLabel = badgeOnOff(t.SystemProxy.Enabled)
			if t.SystemProxy.Service != "" {
				spLabel += " " + cDim("("+t.SystemProxy.Service+")")
			}
		}

		printSubHeader("Quick Toggles & Overrides", "")
		printMenuItem("1", "TUN mode", badgeOnOff(t.TUNEnabled))
		printMenuItem("2", "TUN stack", cCyan(t.TUNStack))
		printMenuItem("3", "Tailscale bypass", badgeOnOff(t.TailscaleBypass))
		printMenuItem("4", "System proxy", spLabel)
		printMenuItem("5", "Allow LAN", badgeOnOff(t.AllowLAN))
		printMenuItem("6", "IPv6", badgeOnOff(t.IPv6))
		printMenuItem("7", "Proxy mode", cCyan(t.Mode))
		printMenuItem("8", "Mixed port", cCyan(strconv.Itoa(t.MixedPort)))
		printMenuItem("9", "Show override.yaml", "print raw YAML")
		printMenuItem("10", "Import override.yaml", "load from file")
		printMenuItem("11", "Clear override.yaml", "reset to empty")
		printMenuItem("0", "Back", "")
		printDivider(58)

		sub, ok := promptLine(r, cCyanB("› ")+"Select [0-11]: ")
		if !ok || sub == "" || sub == "0" {
			return nil
		}

		var actionErr error
		switch sub {
		case "1":
			next := !t.TUNEnabled
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{TUNEnabled: &next})
			actionErr = err
			if err == nil {
				fmt.Printf("TUN mode -> %s\n", onOff(res.Toggles.TUNEnabled))
				if res.Applied != nil {
					printApplyResult(*res.Applied)
				}
			}
		case "2":
			stack, ok := promptDefault(r, "TUN stack [mips/mixed/system/gvisor]", t.TUNStack)
			if !ok {
				continue
			}
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{TUNStack: &stack})
			actionErr = err
			if err == nil {
				fmt.Printf("TUN stack -> %s\n", res.Toggles.TUNStack)
				if res.Applied != nil {
					printApplyResult(*res.Applied)
				}
			}
		case "3":
			next := !t.TailscaleBypass
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{TailscaleBypass: &next})
			actionErr = err
			if err == nil {
				fmt.Printf("Tailscale bypass -> %s\n", onOff(res.Toggles.TailscaleBypass))
				if res.Applied != nil {
					printApplyResult(*res.Applied)
				}
			}
		case "4":
			next := !t.SystemProxy.Enabled
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{SystemProxy: &next})
			actionErr = err
			if err == nil {
				fmt.Printf("System proxy -> %s\n", onOff(res.Toggles.SystemProxy.Enabled))
			}
		case "5":
			next := !t.AllowLAN
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{AllowLAN: &next})
			actionErr = err
			if err == nil {
				fmt.Printf("Allow LAN -> %s\n", onOff(res.Toggles.AllowLAN))
				if res.Applied != nil {
					printApplyResult(*res.Applied)
				}
			}
		case "6":
			next := !t.IPv6
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{IPv6: &next})
			actionErr = err
			if err == nil {
				fmt.Printf("IPv6 -> %s\n", onOff(res.Toggles.IPv6))
				if res.Applied != nil {
					printApplyResult(*res.Applied)
				}
			}
		case "7":
			mode, ok := promptDefault(r, "Proxy mode [rule/global/direct]", t.Mode)
			if !ok {
				continue
			}
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{Mode: &mode})
			actionErr = err
			if err == nil {
				fmt.Printf("Proxy mode -> %s\n", res.Toggles.Mode)
				if res.Applied != nil {
					printApplyResult(*res.Applied)
				}
			}
		case "8":
			portStr, ok := promptDefault(r, "Mixed port [1-65535]", strconv.Itoa(t.MixedPort))
			if !ok {
				continue
			}
			port, err := strconv.Atoi(portStr)
			if err != nil {
				actionErr = fmt.Errorf("invalid port %q", portStr)
				break
			}
			res, err := mgr.ApplyQuickToggles(ctx, manager.TogglePatch{MixedPort: &port})
			actionErr = err
			if err == nil {
				fmt.Printf("Mixed port -> %d\n", res.Toggles.MixedPort)
				if res.Applied != nil {
					printApplyResult(*res.Applied)
				}
			}
		case "9":
			actionErr = cmdOverride(ctx, mgr, []string{"show"})
		case "10":
			path, ok := promptLine(r, "Path to override YAML file: ")
			if !ok || path == "" {
				continue
			}
			actionErr = cmdOverride(ctx, mgr, []string{"set", path})
		case "11":
			actionErr = cmdOverride(ctx, mgr, []string{"clear"})
		default:
			fmt.Printf("Invalid option: %q\n", sub)
			continue
		}

		if actionErr != nil {
			printErr(actionErr)
		}
	}
}

func menuSettings(mgr *manager.Manager, r *bufio.Reader) error {
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	fmt.Printf("Current settings:\n")
	fmt.Printf("  1. target_config     = %s\n", cfg.TargetConfig)
	fmt.Printf("  2. work_dir          = %s\n", cfg.WorkDir)
	fmt.Printf("  3. api_url           = %s\n", cfg.APIURL)
	fmt.Printf("  4. secret            = %s\n", maskSecret(cfg.Secret))
	fmt.Printf("  5. webui_url         = %s\n", cfg.WebUIURL)
	fmt.Printf("  6. proxy_url         = %s\n", cfg.ProxyURL)
	fmt.Printf("  7. listen_addr       = %s\n", cfg.ListenAddr)
	fmt.Printf("  8. mihomo_binary     = %s\n", cfg.MihomoBinary)
	fmt.Printf("  9. validate_on_apply = %v\n", cfg.ValidateOnApply)
	fmt.Printf(" 10. reload_on_apply   = %v\n", cfg.ReloadOnApply)

	keyMap := map[string]string{
		"1":  "target_config",
		"2":  "work_dir",
		"3":  "api_url",
		"4":  "secret",
		"5":  "webui_url",
		"6":  "proxy_url",
		"7":  "listen_addr",
		"8":  "mihomo_binary",
		"9":  "validate_on_apply",
		"10": "reload_on_apply",
	}
	sel, ok := promptLine(r, "Select setting number to edit (blank to return): ")
	if !ok || sel == "" {
		return nil
	}
	key, exists := keyMap[sel]
	if !exists {
		return fmt.Errorf("invalid setting number %q", sel)
	}
	val, ok := promptLine(r, fmt.Sprintf("New value for %s: ", key))
	if !ok {
		return nil
	}
	return cmdConfig(mgr, []string{"set", key, val})
}

func menuServe(mgr *manager.Manager, r *bufio.Reader) error {
	cfg, err := mgr.GetSettings()
	if err != nil {
		return err
	}
	wst := service.GetWebUIStatus(mgr.Store.Root)
	url := "http://" + cfg.ListenAddr
	statusMeta := "stopped"
	if wst.Running {
		statusMeta = "running in background · " + url
	}

	printSubHeader("Miko Web UI", statusMeta)
	printMenuItem("1", "Enable background service", "auto-start on login ("+url+")")
	printMenuItem("2", "Open in browser", "open "+url)
	printMenuItem("3", "Restart background service", "restart background Web UI")
	printMenuItem("4", "Stop background service", "disable auto-start Web UI")
	printMenuItem("5", "Run in foreground", "Ctrl+C to stop")
	printMenuItem("0", "Back", "")
	printDivider(58)

	choice, ok := promptLine(r, cCyanB("› ")+"Select [0-5]: ")
	if !ok || choice == "" || choice == "0" {
		return nil
	}
	switch choice {
	case "1":
		if err := cmdServe(mgr, []string{"--daemon", "--addr", cfg.ListenAddr}); err != nil {
			return err
		}
		_ = service.OpenInBrowser(url)
		return nil
	case "2":
		if !wst.Running {
			fmt.Printf("Note: background Web UI is not running yet (choose option 1 to enable).\n")
		}
		return service.OpenInBrowser(url)
	case "3":
		return cmdServe(mgr, []string{"--restart", "--addr", cfg.ListenAddr})
	case "4":
		return cmdServe(mgr, []string{"--stop"})
	case "5":
		addr, ok := promptDefault(r, "Web UI listen address (Ctrl+C to stop and return)", cfg.ListenAddr)
		if !ok {
			return nil
		}
		return cmdServe(mgr, []string{"--addr", addr})
	default:
		return fmt.Errorf("invalid option %q", choice)
	}
}

func menuUninstall(mgr *manager.Manager, r *bufio.Reader) (bool, error) {
	confirm, ok := promptDefault(r, "Uninstall miko from this machine? [y/N]", "N")
	if !ok || (!strings.EqualFold(confirm, "y") && !strings.EqualFold(confirm, "yes")) {
		fmt.Println("Cancelled.")
		return false, nil
	}

	var args []string
	cfg, err := mgr.GetSettings()
	if err == nil {
		if st := service.GetStatus(cfg); st.Installed {
			rmSvc, ok := promptDefault(r, fmt.Sprintf("Also stop & uninstall Mihomo service (%s)? [Y/n]", st.Mode), "Y")
			if ok && (strings.EqualFold(rmSvc, "n") || strings.EqualFold(rmSvc, "no")) {
				args = append(args, "--keep-service")
			}
		}
	}

	purgeStr, ok := promptDefault(r, fmt.Sprintf("Also delete all data in %s (profiles/backups/mihomo)? [y/N]", mgr.Store.Root), "N")
	if ok && (strings.EqualFold(purgeStr, "y") || strings.EqualFold(purgeStr, "yes")) {
		args = append(args, "--purge")
	}

	if err := cmdUninstall(mgr, args); err != nil {
		return false, err
	}
	return true, nil
}

func resolveProfileSelection(input string, profiles []store.Profile) string {
	if idx, err := strconv.Atoi(input); err == nil && idx >= 1 && idx <= len(profiles) {
		return profiles[idx-1].Name
	}
	return input
}

func promptLine(r *bufio.Reader, prompt string) (string, bool) {
	fmt.Print(prompt)
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", false
	}
	if err == io.EOF && line == "" {
		return "", false
	}
	return strings.TrimSpace(line), true
}

func promptDefault(r *bufio.Reader, prompt, def string) (string, bool) {
	full := fmt.Sprintf("%s [%s]: ", prompt, def)
	val, ok := promptLine(r, full)
	if !ok {
		return "", false
	}
	if val == "" {
		return def, true
	}
	return val, true
}

func maskSecret(s string) string {
	if s == "" {
		return "(empty)"
	}
	if len(s) <= 4 {
		return "****"
	}
	return s[:2] + strings.Repeat("*", len(s)-4) + s[len(s)-2:]
}
