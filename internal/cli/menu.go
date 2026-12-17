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

		mihomoState := "offline"
		if st.MihomoOnline {
			mihomoState = fmt.Sprintf("online (%s)", st.MihomoVersion)
		}
		svc := service.GetStatus(st.Settings)
		svcState := "not installed"
		if svc.Installed {
			if svc.Running {
				svcState = fmt.Sprintf("running (%s)", svc.Mode)
			} else {
				svcState = fmt.Sprintf("stopped (%s)", svc.Mode)
			}
		}
		active := st.ActiveProfile
		if active == "" {
			active = "none"
		}

		fmt.Printf("\n================================================\n")
		fmt.Printf("  miko %s  |  Mihomo API: %s\n", Version, mihomoState)
		fmt.Printf("  Service: %s\n", svcState)
		fmt.Printf("  Active:  %s  |  Profiles: %d  |  Backups: %d\n", active, st.ProfileCount, st.BackupCount)
		fmt.Printf("  Target:  %s\n", st.TargetConfig)
		fmt.Printf("================================================\n")
		fmt.Println("  1. Profile management       (add / switch / update / replace / list / remove / rollback)")
		fmt.Println("  2. Mihomo service & core    (start / stop / restart / install core & WebUI)")
		fmt.Println("  3. Local config overrides   (merge custom Mihomo fields on apply)")
		fmt.Println("  4. miko settings            (paths / API / secret / proxy)")
		fmt.Println("  5. Hot-reload Mihomo")
		fmt.Println("  6. Start Web UI             (miko serve)")
		fmt.Println("  7. Show full status")
		fmt.Println("  8. Update")
		fmt.Println("  9. Uninstall")
		fmt.Println("  0. Exit")
		fmt.Println("------------------------------------------------")

		choice, ok := promptLine(reader, "Select an option [0-9]: ")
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
			actionErr = menuProfileSubmenu(ctx, mgr, reader)
		case "2":
			actionErr = menuServiceSubmenu(ctx, mgr, reader)
		case "3":
			actionErr = menuOverride(ctx, mgr, reader)
		case "4":
			actionErr = menuSettings(mgr, reader)
		case "5":
			actionErr = cmdReload(ctx, mgr)
		case "6":
			actionErr = menuServe(mgr, reader)
		case "7":
			actionErr = cmdStatus(ctx, mgr)
		case "8":
			actionErr = cmdSelfUpdate(ctx, mgr)
		case "9":
			uninstalled, err := menuUninstall(mgr, reader)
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
			fmt.Printf("\n[Error] %v\n", actionErr)
		}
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

		fmt.Printf("\n--- Profile Management (Active: %s | Total: %d) ---\n", active, len(profiles))
		fmt.Println("  1. Add profile (remote URL or local file)")
		fmt.Println("  2. Switch profile (use)")
		fmt.Println("  3. Update profile (active / specific / all remote)")
		fmt.Println("  4. Replace profile (source or file)")
		fmt.Println("  5. List profiles")
		fmt.Println("  6. Remove profile")
		fmt.Println("  7. Rollback config (restore from backup)")
		fmt.Println("  0. Back to main menu")
		fmt.Println("------------------------------------------------")

		choice, ok := promptLine(r, "Select an option [0-7]: ")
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
			fmt.Printf("\n[Error] %v\n", actionErr)
		}
	}
}

func menuServiceSubmenu(ctx context.Context, mgr *manager.Manager, r *bufio.Reader) error {
	for {
		cfg, err := mgr.GetSettings()
		if err != nil {
			return err
		}
		svc := service.GetStatus(cfg)
		svcLabel := "not installed"
		if svc.Installed {
			if svc.Running {
				svcLabel = fmt.Sprintf("running (%s)", svc.Mode)
			} else {
				svcLabel = fmt.Sprintf("stopped (%s)", svc.Mode)
			}
		}

		fmt.Printf("\n--- Mihomo Service & Core (%s) ---\n", svcLabel)
		fmt.Println("  1. Start Mihomo service")
		fmt.Println("  2. Stop Mihomo service")
		fmt.Println("  3. Restart Mihomo service")
		fmt.Println("  4. Service status")
		fmt.Println("  5. View recent logs")
		fmt.Println("  6. Install / register system service (launchd / systemd)")
		fmt.Println("  7. Uninstall system service")
		fmt.Println("  8. Install / upgrade Mihomo core binary")
		fmt.Println("  9. Install / upgrade Zashboard WebUI")
		fmt.Println("  0. Back to main menu")
		fmt.Println("------------------------------------------------")

		choice, ok := promptLine(r, "Select an option [0-9]: ")
		if !ok || choice == "0" || choice == "b" || choice == "back" {
			return nil
		}

		var actionErr error
		switch choice {
		case "1":
			actionErr = cmdService(mgr, []string{"start"})
		case "2":
			actionErr = cmdService(mgr, []string{"stop"})
		case "3":
			actionErr = cmdService(mgr, []string{"restart"})
		case "4":
			actionErr = cmdService(mgr, []string{"status"})
		case "5":
			actionErr = cmdService(mgr, []string{"logs", "-n", "40"})
		case "6":
			var args []string
			args = append(args, "install")
			if runtime.GOOS == "darwin" {
				ans, ok := promptDefault(r, "Install as root LaunchDaemon (required for TUN mode)? [Y/n]", "Y")
				if !ok {
					continue
				}
				if !strings.EqualFold(ans, "n") && !strings.EqualFold(ans, "no") {
					args = append(args, "--daemon")
				}
			}
			actionErr = cmdService(mgr, args)
		case "7":
			confirm, ok := promptDefault(r, "Confirm uninstall Mihomo service? [y/N]", "N")
			if !ok || (!strings.EqualFold(confirm, "y") && !strings.EqualFold(confirm, "yes")) {
				fmt.Println("Cancelled.")
				continue
			}
			actionErr = cmdService(mgr, []string{"uninstall"})
		case "8":
			defPath := service.ResolveBinaryPath(cfg.MihomoBinary)
			targetPath, ok := promptDefault(r, "Install path for mihomo binary", defPath)
			if !ok {
				continue
			}
			actionErr = cmdCore(ctx, mgr, []string{"install", "--path", targetPath})
		case "9":
			actionErr = cmdCore(ctx, mgr, []string{"install-ui"})
		case "":
			continue
		default:
			fmt.Printf("Invalid option: %q\n", choice)
			continue
		}

		if actionErr != nil {
			fmt.Printf("\n[Error] %v\n", actionErr)
		}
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
		return cmdUpdate(ctx, mgr, nil)
	case "2":
		return cmdUpdate(ctx, mgr, []string{"--all"})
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
		return cmdUpdate(ctx, mgr, []string{resolveProfileSelection(sel, profiles)})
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
	fmt.Println("  1. Show override.yaml")
	fmt.Println("  2. Import override.yaml from file")
	fmt.Println("  3. Clear override.yaml")
	sub, ok := promptLine(r, "Choose [1-3]: ")
	if !ok || sub == "" {
		return nil
	}
	switch sub {
	case "1":
		return cmdOverride(ctx, mgr, []string{"show"})
	case "2":
		path, ok := promptLine(r, "Path to override YAML file: ")
		if !ok || path == "" {
			return nil
		}
		return cmdOverride(ctx, mgr, []string{"set", path})
	case "3":
		return cmdOverride(ctx, mgr, []string{"clear"})
	default:
		return fmt.Errorf("invalid selection %q", sub)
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
	addr, ok := promptDefault(r, "Web UI listen address (Ctrl+C to stop and return)", cfg.ListenAddr)
	if !ok {
		return nil
	}
	return cmdServe(mgr, []string{"--addr", addr})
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
