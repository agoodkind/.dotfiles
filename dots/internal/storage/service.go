package storage

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"text/template"

	"goodkind.io/.dotfiles/internal/cmdexec"
)

type targetOS string

const (
	osDarwin targetOS = "darwin"
	osLinux  targetOS = "linux"

	serviceDirPerm  = 0o750
	serviceFilePerm = 0o600

	launchdCleanLabel = "io.goodkind.dots-storage-clean"
	launchdEvictLabel = "io.goodkind.dots-storage-evict"
	launchdLinksLabel = "io.goodkind.dots-storage-links"

	legacyCleanLabel = "io.goodkind.clean-scratch-tmp"
	legacyLinksLabel = "io.goodkind.sync-build-root"

	systemdCleanUnit = "dots-storage-clean"
	systemdEvictUnit = "dots-storage-evict"
	systemdLinksUnit = "dots-storage-links"

	tmplLaunchdClean      = "templates/launchd-clean.plist.tmpl"
	tmplLaunchdEvict      = "templates/launchd-evict.plist.tmpl"
	tmplLaunchdLinks      = "templates/launchd-links.plist.tmpl"
	tmplSystemdService    = "templates/systemd-unit.service.tmpl"
	tmplSystemdTimer      = "templates/systemd-clean.timer.tmpl"
	tmplSystemdEvictTimer = "templates/systemd-evict.timer.tmpl"
	tmplSystemdPath       = "templates/systemd-links.path.tmpl"

	secondsPerMinute = 60
)

//go:embed templates/*.tmpl
var unitTemplates embed.FS

type launchdCleanTemplateData struct {
	Label       string
	DotsBinary  string
	CleanHour   int
	CleanMinute int
	LogPath     string
}

type launchdEvictTemplateData struct {
	Label           string
	DotsBinary      string
	IntervalSeconds int
	LogPath         string
}

type launchdLinksTemplateData struct {
	Label      string
	DotsBinary string
	WatchPaths []string
	LogPath    string
}

type systemdServiceTemplateData struct {
	Description string
	DotsBinary  string
	Subcommand  string
}

type systemdPathTemplateData struct {
	WatchPaths []string
}

type unitTemplateModel interface {
	launchdCleanTemplateData |
		launchdEvictTemplateData |
		launchdLinksTemplateData |
		systemdServiceTemplateData |
		ScheduleConfig |
		systemdPathTemplateData
}

// InstallServices writes and activates platform background units for storage.
//
// On macOS, InstallServices writes user LaunchAgents under
// ~/Library/LaunchAgents and reloads them with launchctl. On Linux, it writes
// systemd user service, timer, and path units under $XDG_CONFIG_HOME.
//
// Example:
//
//	if err := storage.InstallServices(ctx, "/Users/me/.local/bin/dots", cfg, false); err != nil {
//	    return err
//	}
func InstallServices(
	ctx context.Context,
	dotsBinary string,
	cfg Config,
	dryRun bool,
) error {
	switch targetOS(runtime.GOOS) {
	case osDarwin:
		return installLaunchdServices(ctx, dotsBinary, cfg, dryRun)
	case osLinux:
		return installSystemdServices(ctx, dotsBinary, cfg, dryRun)
	default:
		return nil
	}
}

func installLaunchdServices(
	ctx context.Context,
	dotsBinary string,
	cfg Config,
	dryRun bool,
) error {
	home, err := os.UserHomeDir()
	if err != nil {
		slog.ErrorContext(ctx, "storage: installLaunchdServices: resolving home", "err", err)

		return fmt.Errorf("resolve home directory: %w", err)
	}

	agentsDir := filepath.Join(home, "Library", "LaunchAgents")
	logsDir := filepath.Join(home, "Library", "Logs")
	domain := "gui/" + strconv.Itoa(os.Getuid())

	cleanPlist, err := RenderLaunchdCleanPlist(dotsBinary, logsDir, cfg.Schedule)
	if err != nil {
		return err
	}

	evictPlist, err := RenderLaunchdEvictPlist(dotsBinary, logsDir, cfg.Schedule)
	if err != nil {
		return err
	}

	linksPlist, err := RenderLaunchdLinksPlist(dotsBinary, logsDir, cfg.BuildRoot.WatchPaths)
	if err != nil {
		return err
	}

	if dryRun {
		return nil
	}

	if err := os.MkdirAll(agentsDir, serviceDirPerm); err != nil {
		slog.ErrorContext(ctx, "storage: installLaunchdServices: creating dir", "err", err)

		return fmt.Errorf("create LaunchAgents dir: %w", err)
	}

	agentsRoot, err := os.OpenRoot(agentsDir)
	if err != nil {
		slog.ErrorContext(ctx, "storage: installLaunchdServices: opening dir", "err", err)

		return fmt.Errorf("open LaunchAgents dir: %w", err)
	}

	defer func() { _ = agentsRoot.Close() }()

	removeLaunchdAgent(ctx, domain, agentsRoot, legacyCleanLabel)
	removeLaunchdAgent(ctx, domain, agentsRoot, legacyLinksLabel)
	removeLaunchdAgent(ctx, domain, agentsRoot, launchdEvictLabel)

	if err := writeAndReloadLaunchdAgent(
		ctx,
		domain,
		agentsRoot,
		agentsDir,
		launchdCleanLabel,
		cleanPlist,
	); err != nil {
		return err
	}

	if cfg.Schedule.EvictIntervalMinutes > 0 {
		if err := writeAndReloadLaunchdAgent(
			ctx,
			domain,
			agentsRoot,
			agentsDir,
			launchdEvictLabel,
			evictPlist,
		); err != nil {
			return err
		}
	}

	return writeAndReloadLaunchdAgent(
		ctx,
		domain,
		agentsRoot,
		agentsDir,
		launchdLinksLabel,
		linksPlist,
	)
}

func removeLaunchdAgent(
	ctx context.Context,
	domain string,
	agentsRoot *os.Root,
	label string,
) {
	fileName := label + ".plist"
	if _, err := agentsRoot.Stat(fileName); err != nil {
		return
	}

	_ = cmdexec.Run(ctx, "launchctl", "bootout", domain+"/"+label)
	_ = agentsRoot.Remove(fileName)
	slog.DebugContext(ctx, "storage: removed launchd agent", "label", label)
}

func writeAndReloadLaunchdAgent(
	ctx context.Context,
	domain string,
	agentsRoot *os.Root,
	agentsDir string,
	label string,
	content string,
) error {
	fileName := label + ".plist"
	if err := agentsRoot.WriteFile(fileName, []byte(content), serviceFilePerm); err != nil {
		slog.ErrorContext(
			ctx,
			"storage: writeAndReloadLaunchdAgent: writing plist",
			"file",
			fileName,
			"err",
			err,
		)

		return fmt.Errorf("write %s: %w", fileName, err)
	}

	plistPath := filepath.Join(agentsDir, fileName)
	_ = cmdexec.Run(ctx, "launchctl", "bootout", domain+"/"+label)
	if err := cmdexec.Run(ctx, "launchctl", "bootstrap", domain, plistPath); err != nil {
		slog.WarnContext(
			ctx,
			"storage: writeAndReloadLaunchdAgent: bootstrap failed",
			"label",
			label,
			"err",
			err,
		)

		return fmt.Errorf("bootstrap launchd agent %s: %w", label, err)
	}

	return nil
}

func installSystemdServices(
	ctx context.Context,
	dotsBinary string,
	cfg Config,
	dryRun bool,
) error {
	home, err := os.UserHomeDir()
	if err != nil {
		slog.ErrorContext(ctx, "storage: installSystemdServices: resolving home", "err", err)

		return fmt.Errorf("resolve home directory: %w", err)
	}

	configHome := resolveXDGDir(xdgConfigHomeEnvKey, home, ".config")
	unitDir := filepath.Join(configHome, "systemd", "user")

	units, err := renderAllSystemdUnits(dotsBinary, cfg)
	if err != nil {
		return err
	}

	if dryRun {
		return nil
	}

	if err := os.MkdirAll(unitDir, serviceDirPerm); err != nil {
		slog.ErrorContext(ctx, "storage: installSystemdServices: creating dir", "err", err)

		return fmt.Errorf("create systemd user dir: %w", err)
	}

	unitRoot, err := os.OpenRoot(unitDir)
	if err != nil {
		slog.ErrorContext(ctx, "storage: installSystemdServices: opening dir", "err", err)

		return fmt.Errorf("open systemd user dir: %w", err)
	}

	defer func() { _ = unitRoot.Close() }()

	for name, content := range units {
		if err := unitRoot.WriteFile(name, []byte(content), serviceFilePerm); err != nil {
			slog.ErrorContext(
				ctx,
				"storage: installSystemdServices: writing unit",
				"unit",
				name,
				"err",
				err,
			)

			return fmt.Errorf("write systemd unit %s: %w", name, err)
		}
	}

	reloadSystemdUserUnits(ctx, cfg.Schedule.EvictIntervalMinutes > 0)

	return nil
}

func renderAllSystemdUnits(dotsBinary string, cfg Config) (map[string]string, error) {
	cleanService, err := RenderSystemdService(dotsBinary, "clean", "Run dots storage cleanup")
	if err != nil {
		return nil, err
	}

	cleanTimer, err := RenderSystemdCleanTimer(cfg.Schedule)
	if err != nil {
		return nil, err
	}

	evictService, err := RenderSystemdService(dotsBinary, "evict", "Evict old dots build caches")
	if err != nil {
		return nil, err
	}

	evictTimer, err := RenderSystemdEvictTimer(cfg.Schedule)
	if err != nil {
		return nil, err
	}

	linksService, err := RenderSystemdService(
		dotsBinary,
		"sync-links",
		"Sync dots build-root symlink",
	)
	if err != nil {
		return nil, err
	}

	linksPath, err := RenderSystemdLinksPath(cfg.BuildRoot.WatchPaths)
	if err != nil {
		return nil, err
	}

	return map[string]string{
		systemdCleanUnit + ".service": cleanService,
		systemdCleanUnit + ".timer":   cleanTimer,
		systemdEvictUnit + ".service": evictService,
		systemdEvictUnit + ".timer":   evictTimer,
		systemdLinksUnit + ".service": linksService,
		systemdLinksUnit + ".path":    linksPath,
	}, nil
}

func reloadSystemdUserUnits(ctx context.Context, evictEnabled bool) {
	evictAction := "disable"
	if evictEnabled {
		evictAction = "enable"
	}

	if path, err := exec.LookPath("systemctl"); err == nil && path != "" {
		_ = cmdexec.Run(ctx, "systemctl", "--user", "daemon-reload")
		_ = cmdexec.Run(
			ctx,
			"systemctl",
			"--user",
			"enable",
			"--now",
			systemdCleanUnit+".timer",
			systemdLinksUnit+".path",
		)
		_ = cmdexec.Run(ctx, "systemctl", "--user", evictAction, "--now", systemdEvictUnit+".timer")
	}
}

func renderUnitTemplate[T unitTemplateModel](name string, data T) (string, error) {
	raw, err := unitTemplates.ReadFile(name)
	if err != nil {
		slog.Error("storage: renderUnitTemplate: reading template", "name", name, "err", err)

		return "", fmt.Errorf("read unit template %s: %w", name, err)
	}

	parsed, err := template.New(name).Parse(string(raw))
	if err != nil {
		slog.Error("storage: renderUnitTemplate: parsing template", "name", name, "err", err)

		return "", fmt.Errorf("parse unit template %s: %w", name, err)
	}

	var buf bytes.Buffer
	if err := parsed.Execute(&buf, data); err != nil {
		slog.Error("storage: renderUnitTemplate: executing template", "name", name, "err", err)

		return "", fmt.Errorf("execute unit template %s: %w", name, err)
	}

	return buf.String(), nil
}

// RenderLaunchdCleanPlist renders the macOS LaunchAgent plist for cleanup.
//
// The rendered plist executes `dots storage clean` at the configured local
// hour and minute each day and writes logs under logsDir.
//
// Example:
//
//	plist, err := storage.RenderLaunchdCleanPlist("/bin/dots", "/tmp", sched)
//	if err != nil {
//	    return err
//	}
//	fmt.Println(plist)
func RenderLaunchdCleanPlist(
	dotsBinary string,
	logsDir string,
	schedule ScheduleConfig,
) (string, error) {
	return renderUnitTemplate(
		tmplLaunchdClean,
		launchdCleanTemplateData{
			Label:       launchdCleanLabel,
			DotsBinary:  dotsBinary,
			CleanHour:   schedule.CleanHour,
			CleanMinute: schedule.CleanMinute,
			LogPath:     filepath.Join(logsDir, "dots-storage-clean.log"),
		},
	)
}

// RenderLaunchdEvictPlist renders the macOS LaunchAgent plist for eviction.
//
// The rendered plist executes `dots storage evict` at the configured interval
// and writes logs under logsDir.
//
// Example:
//
//	plist, err := storage.RenderLaunchdEvictPlist("/bin/dots", "/tmp", sched)
//	if err != nil {
//	    return err
//	}
//	fmt.Println(plist)
func RenderLaunchdEvictPlist(
	dotsBinary string,
	logsDir string,
	schedule ScheduleConfig,
) (string, error) {
	return renderUnitTemplate(
		tmplLaunchdEvict,
		launchdEvictTemplateData{
			Label:           launchdEvictLabel,
			DotsBinary:      dotsBinary,
			IntervalSeconds: schedule.EvictIntervalMinutes * secondsPerMinute,
			LogPath:         filepath.Join(logsDir, "dots-storage-evict.log"),
		},
	)
}

// RenderLaunchdLinksPlist renders the macOS mount-watching LaunchAgent plist.
//
// The rendered plist runs `dots storage sync-links` at login and whenever any
// directory in watchPaths changes.
//
// Example:
//
//	plist, err := storage.RenderLaunchdLinksPlist("/bin/dots", "/tmp", []string{"/Volumes"})
//	if err != nil {
//	    return err
//	}
//	fmt.Println(plist)
func RenderLaunchdLinksPlist(
	dotsBinary string,
	logsDir string,
	watchPaths []string,
) (string, error) {
	return renderUnitTemplate(
		tmplLaunchdLinks,
		launchdLinksTemplateData{
			Label:      launchdLinksLabel,
			DotsBinary: dotsBinary,
			WatchPaths: watchPaths,
			LogPath:    filepath.Join(logsDir, "dots-storage-links.log"),
		},
	)
}

// RenderSystemdService renders a oneshot Linux systemd user service unit.
//
// The rendered service invokes `dots storage` with subcommand and uses
// description for the systemd Unit header.
//
// Example:
//
//	unit, err := storage.RenderSystemdService("/bin/dots", "clean", "Run cleanup")
//	if err != nil {
//	    return err
//	}
//	fmt.Println(unit)
func RenderSystemdService(
	dotsBinary string,
	subcommand string,
	description string,
) (string, error) {
	return renderUnitTemplate(
		tmplSystemdService,
		systemdServiceTemplateData{
			Description: description,
			DotsBinary:  dotsBinary,
			Subcommand:  subcommand,
		},
	)
}

// RenderSystemdCleanTimer renders the Linux systemd user timer for cleanup.
//
// The rendered timer schedules daily execution at the hour and minute defined
// in schedule with persistent catch-up enabled.
//
// Example:
//
//	timer, err := storage.RenderSystemdCleanTimer(storage.ScheduleConfig{CleanHour: 3})
//	if err != nil {
//	    return err
//	}
//	fmt.Println(timer)
func RenderSystemdCleanTimer(schedule ScheduleConfig) (string, error) {
	return renderUnitTemplate(tmplSystemdTimer, schedule)
}

// RenderSystemdEvictTimer renders the Linux systemd user timer for eviction.
//
// The rendered timer runs `dots-storage-evict.service` at the interval that
// schedule defines.
//
// Example:
//
//	timer, err := storage.RenderSystemdEvictTimer(
//	    storage.ScheduleConfig{EvictIntervalMinutes: 15},
//	)
//	if err != nil {
//	    return err
//	}
//	fmt.Println(timer)
func RenderSystemdEvictTimer(schedule ScheduleConfig) (string, error) {
	return renderUnitTemplate(tmplSystemdEvictTimer, schedule)
}

// RenderSystemdLinksPath renders the Linux systemd user path unit for mounts.
//
// The rendered path unit triggers `dots-storage-links.service` whenever any
// directory in watchPaths changes.
//
// Example:
//
//	unit, err := storage.RenderSystemdLinksPath([]string{"/mnt", "/media"})
//	if err != nil {
//	    return err
//	}
//	fmt.Println(unit)
func RenderSystemdLinksPath(watchPaths []string) (string, error) {
	return renderUnitTemplate(
		tmplSystemdPath,
		systemdPathTemplateData{
			WatchPaths: watchPaths,
		},
	)
}
