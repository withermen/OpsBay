package webserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ErrReloadDisabled is returned when a reload is attempted while the feature is
// switched off. OpsBay never mutates a real web server unless the operator
// explicitly opts in.
var ErrReloadDisabled = errors.New("web server reload is disabled")

// ErrServerUnavailable is returned when the configured binary cannot be found.
var ErrServerUnavailable = errors.New("web server binary not available")

// ServerInfo describes one detected web server installation.
type ServerInfo struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	ConfigDir string `json:"config_dir"`
}

// Status is the payload of GET /api/v1/webserver/status.
type Status struct {
	ReloadEnabled bool         `json:"reload_enabled"`
	Servers       []ServerInfo `json:"servers"`
}

// ManagerOptions configures the Manager.
type ManagerOptions struct {
	// ReloadEnabled gates every filesystem write and reload call.
	ReloadEnabled bool
	// NginxBin / CaddyBin are binary names or absolute paths.
	NginxBin string
	CaddyBin string
	// NginxSitesDir / CaddySitesDir are where generated configs are written.
	NginxSitesDir string
	CaddySitesDir string
	// Timeout bounds every subprocess call.
	Timeout time.Duration
}

// Manager detects installed web servers and performs guarded reloads.
type Manager struct {
	opts ManagerOptions
}

// NewManager builds a Manager, applying defaults for empty options.
func NewManager(opts ManagerOptions) *Manager {
	if opts.NginxBin == "" {
		opts.NginxBin = "nginx"
	}
	if opts.CaddyBin == "" {
		opts.CaddyBin = "caddy"
	}
	if opts.NginxSitesDir == "" {
		opts.NginxSitesDir = "/etc/nginx/conf.d"
	}
	if opts.CaddySitesDir == "" {
		opts.CaddySitesDir = "/etc/caddy/sites"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	return &Manager{opts: opts}
}

// ReloadEnabled reports whether writes and reloads are permitted.
func (m *Manager) ReloadEnabled() bool { return m.opts.ReloadEnabled }

// Status reports which engines are installed on this host.
func (m *Manager) Status() Status {
	return Status{
		ReloadEnabled: m.opts.ReloadEnabled,
		Servers: []ServerInfo{
			m.info(ServerNginx, m.opts.NginxBin, m.opts.NginxSitesDir),
			m.info(ServerCaddy, m.opts.CaddyBin, m.opts.CaddySitesDir),
		},
	}
}

func (m *Manager) info(name Server, bin, dir string) ServerInfo {
	info := ServerInfo{Name: string(name), ConfigDir: dir}
	path, err := exec.LookPath(bin)
	if err != nil {
		return info
	}
	info.Available = true
	info.Path = path
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var args []string
	if name == ServerNginx {
		args = []string{"-v"}
	} else {
		args = []string{"version"}
	}
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if err != nil && len(out) == 0 {
		return info
	}
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0])
	info.Version = strings.TrimSpace(line)
	return info
}

// ReloadResult reports what a (guarded) apply operation did.
type ReloadResult struct {
	Server    Server    `json:"server"`
	Path      string    `json:"path"`
	Written   bool      `json:"written"`
	Tested    bool      `json:"tested"`
	Reloaded  bool      `json:"reloaded"`
	Output    string    `json:"output"`
	AppliedAt time.Time `json:"applied_at"`
}

// Apply writes the rendered config to the engine's sites directory, runs the
// engine's own config test and then reloads it.
//
// Every step is skipped unless ReloadEnabled is set. Subprocesses are invoked
// with argument arrays (never through a shell) and a hard timeout.
func (m *Manager) Apply(ctx context.Context, r *Rendered) (*ReloadResult, error) {
	if !m.opts.ReloadEnabled {
		return nil, ErrReloadDisabled
	}
	if r == nil {
		return nil, fmt.Errorf("%w: nothing to apply", ErrInvalidConfig)
	}
	if !r.Validation.OK {
		return nil, fmt.Errorf("%w: refusing to apply an invalid config", ErrInvalidConfig)
	}

	bin, dir := m.opts.NginxBin, m.opts.NginxSitesDir
	if r.Server == ServerCaddy {
		bin, dir = m.opts.CaddyBin, m.opts.CaddySitesDir
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrServerUnavailable, bin)
	}

	res := &ReloadResult{Server: r.Server, Path: filepath.Join(dir, r.Filename)}

	if err := writeFileAtomic(dir, r.Filename, []byte(r.Config)); err != nil {
		return nil, err
	}
	res.Written = true

	testArgs := []string{"-t"}
	if r.Server == ServerCaddy {
		testArgs = []string{"validate", "--config", res.Path}
	}
	out, err := m.run(ctx, path, testArgs...)
	res.Output = out
	if err != nil {
		// Roll back: remove the file we just wrote so the server keeps its
		// previous, known-good state.
		_ = os.Remove(res.Path)
		res.Written = false
		return res, fmt.Errorf("%w: config test failed: %s", ErrInvalidConfig, strings.TrimSpace(out))
	}
	res.Tested = true

	reloadArgs := []string{"-s", "reload"}
	if r.Server == ServerCaddy {
		reloadArgs = []string{"reload", "--config", res.Path}
	}
	out2, err := m.run(ctx, path, reloadArgs...)
	if out2 != "" {
		res.Output = strings.TrimSpace(res.Output + "\n" + out2)
	}
	if err != nil {
		return res, fmt.Errorf("reload failed: %s", strings.TrimSpace(out2))
	}
	res.Reloaded = true
	res.AppliedAt = time.Now().UTC()
	return res, nil
}

func (m *Manager) run(ctx context.Context, bin string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, m.opts.Timeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, args...).CombinedOutput()
	return string(out), err
}

// writeFileAtomic writes data to dir/name via a temp file + rename so a crash
// can never leave a half-written config behind.
func writeFileAtomic(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	// Guard against path traversal in the generated filename.
	if name != filepath.Base(name) || strings.Contains(name, "..") {
		return fmt.Errorf("%w: unsafe filename %q", ErrInvalidConfig, name)
	}
	tmp, err := os.CreateTemp(dir, ".opsbay-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close config: %w", err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("chmod config: %w", err)
	}
	if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("install config: %w", err)
	}
	return nil
}
