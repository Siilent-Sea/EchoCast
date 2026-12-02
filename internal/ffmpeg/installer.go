package ffmpeg

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"echocast/internal/store"
	"golang.org/x/sync/errgroup"
)

var (
	ErrInstallRunning   = errors.New("media tool install already running")
	ErrInstallFinishing = errors.New("media tools are being activated")
)

type InstallStatus struct {
	ID              string `json:"id,omitempty"`
	Stage           string `json:"stage"`
	Mirror          Mirror `json:"mirror"`
	DownloadedBytes int64  `json:"downloaded_bytes"`
	TotalBytes      int64  `json:"total_bytes"`
	SpeedBPS        int64  `json:"speed_bps"`
	Error           string `json:"error,omitempty"`
}

// InstallOptions are set by the embedding server, never by an API caller.
type InstallOptions struct {
	Transport http.RoundTripper
	Packages  [2]Package
}

type Installer struct {
	ctx        context.Context
	dataDir    string
	supervisor *Supervisor
	activate   func()
	opts       InstallOptions

	mu            sync.Mutex
	status        InstallStatus
	cancel        context.CancelFunc
	done          chan struct{}
	downloadStart time.Time
	closed        bool
}

func NewInstaller(ctx context.Context, dataDir string, supervisor *Supervisor, activate func(), options InstallOptions) *Installer {
	if options.Packages[0].Tool == "" {
		options.Packages = toolPackages[runtime.GOOS+"/"+runtime.GOARCH]
	}
	return &Installer{ctx: ctx, dataDir: dataDir, supervisor: supervisor, activate: activate, opts: options,
		status: InstallStatus{Stage: "idle", Mirror: NPMMirror}}
}

func (i *Installer) Start(mirror Mirror) (InstallStatus, error) {
	if mirror == "" {
		mirror = NPMMirror
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.cancel != nil {
		return i.snapshot(), ErrInstallRunning
	}
	if mirror.registry() == "" {
		return i.status, ErrMirror
	}
	if i.opts.Packages[0].Tool != "ffmpeg" || i.opts.Packages[1].Tool != "ffprobe" {
		return i.status, ErrUnsupported
	}
	if i.closed || i.ctx.Err() != nil {
		return i.status, context.Canceled
	}
	ctx, cancel := context.WithTimeout(i.ctx, 4*time.Minute)
	i.cancel, i.done = cancel, make(chan struct{})
	i.status = InstallStatus{ID: store.ID(), Stage: "resolving", Mirror: mirror,
		TotalBytes: i.opts.Packages[0].ArchiveBytes + i.opts.Packages[1].ArchiveBytes}
	go i.run(ctx, mirror)
	return i.status, nil
}

func (i *Installer) snapshot() InstallStatus {
	value := i.status
	if value.Stage == "downloading" {
		if elapsed := time.Since(i.downloadStart).Seconds(); elapsed > 0 {
			value.SpeedBPS = int64(float64(value.DownloadedBytes) / elapsed)
		}
	}
	return value
}

func (i *Installer) Status() InstallStatus {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.snapshot()
}

func (i *Installer) Cancel() (InstallStatus, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.status.Stage == "activating" {
		return i.status, ErrInstallFinishing
	}
	if i.cancel != nil {
		i.status.Stage = "canceling"
		i.cancel()
	}
	return i.status, nil
}

func (i *Installer) Close() {
	i.mu.Lock()
	i.closed = true
	if i.cancel != nil && i.status.Stage != "activating" {
		i.cancel()
	}
	done := i.done
	i.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (i *Installer) setStage(value string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.status.Stage == "canceling" {
		return
	}
	i.status.Stage = value
	if value == "downloading" {
		i.downloadStart = time.Now()
	}
}

func (i *Installer) addBytes(n int64) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.status.DownloadedBytes = min(i.status.TotalBytes, i.status.DownloadedBytes+n)
}

func (i *Installer) beginCommit(ctx context.Context) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	i.status.Stage = "activating"
	return nil
}

func (i *Installer) run(ctx context.Context, mirror Mirror) {
	err := i.install(ctx, mirror)
	i.mu.Lock()
	defer i.mu.Unlock()
	switch {
	case err == nil:
		i.status.Stage = "done"
	case errors.Is(ctx.Err(), context.Canceled) && i.status.Stage != "activating":
		i.status.Stage = "canceled"
	default:
		i.status.Stage = "error"
		i.status.Error = installError(err)
	}
	i.cancel()
	i.cancel = nil
	close(i.done)
}

func installError(err error) string {
	switch {
	case errors.Is(err, errIntegrity):
		return "install_integrity"
	case errors.Is(err, errDestination):
		return "install_source"
	case errors.Is(err, errArchive):
		return "install_archive"
	case errors.Is(err, errToolProbe):
		return "install_test"
	case errors.Is(err, errPublish):
		return "install_publish"
	case errors.Is(err, errRollback):
		return "install_rollback"
	case errors.Is(err, errStorage):
		return "install_storage"
	case errors.Is(err, context.DeadlineExceeded):
		return "install_timeout"
	}
	return "install_network"
}

func (i *Installer) install(ctx context.Context, mirror Mirror) error {
	packs := i.opts.Packages
	client := mirrorClient(mirror, i.opts.Transport)
	defer client.CloseIdleConnections()
	var addresses [2]string
	group, groupCtx := errgroup.WithContext(ctx)
	for index, pkg := range packs {
		group.Go(func() error {
			var err error
			addresses[index], err = resolvePackage(groupCtx, client, mirror, pkg)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}

	bin, err := openManagedDirectory(i.dataDir)
	if err != nil {
		return errors.Join(errStorage, err)
	}
	defer bin.Close()
	stage := ".install-" + store.ID()
	if err := bin.Mkdir(stage, 0700); err != nil {
		return errors.Join(errStorage, err)
	}
	keepStage := false
	defer func() {
		if !keepStage {
			bin.RemoveAll(stage)
		}
	}()
	work, err := bin.OpenRoot(stage)
	if err != nil {
		return errors.Join(errStorage, err)
	}
	defer work.Close()

	i.setStage("downloading")
	var sizes [2]transfer
	group, groupCtx = errgroup.WithContext(ctx)
	for index, pkg := range packs {
		group.Go(func() error {
			file, err := work.OpenFile(pkg.Tool+".tgz", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return errors.Join(errStorage, err)
			}
			sizes[index], err = download(groupCtx, client, mirror, addresses[index], pkg, file, i.addBytes)
			closeErr := file.Close()
			if err == nil && closeErr != nil {
				return errors.Join(errStorage, closeErr)
			}
			return err
		})
	}
	if err = group.Wait(); err != nil {
		return err
	}
	i.setStage("verifying")
	for index, pkg := range packs {
		if !sizes[index].verified(pkg) {
			return errIntegrity
		}
	}

	i.setStage("extracting")
	group, groupCtx = errgroup.WithContext(ctx)
	for _, pkg := range packs {
		group.Go(func() error { return unpack(groupCtx, work, pkg) })
	}
	if err = group.Wait(); err != nil {
		return err
	}
	i.setStage("testing")
	group, groupCtx = errgroup.WithContext(ctx)
	for _, pkg := range packs {
		group.Go(func() error {
			if err := i.supervisor.ProbeVersion(groupCtx, pkg.Tool, filepath.Join(work.Name(), binaryName(pkg.Tool))); err != nil {
				return errors.Join(errToolProbe, err)
			}
			return nil
		})
	}
	if err = group.Wait(); err != nil {
		return err
	}

	if err = i.beginCommit(ctx); err != nil {
		return err
	}
	if err = publishTools(bin, stage); err != nil {
		keepStage = errors.Is(err, errRollback)
		return err
	}
	if i.activate != nil {
		i.activate()
	}
	return nil
}

var errToolProbe = errors.New("media tool version check failed")

func unpack(ctx context.Context, root *os.Root, pkg Package) error {
	archive, err := root.Open(pkg.Tool + ".tgz")
	if err != nil {
		return errors.Join(errStorage, err)
	}
	defer archive.Close()
	file, err := root.OpenFile(binaryName(pkg.Tool), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.Join(errStorage, err)
	}
	extractErr := extractBinary(ctx, archive, file, pkg)
	if extractErr == nil {
		if err := file.Chmod(0755); err != nil {
			extractErr = errors.Join(errStorage, err)
		}
	}
	if extractErr == nil {
		if err := file.Sync(); err != nil {
			extractErr = errors.Join(errStorage, err)
		}
	}
	if err := file.Close(); extractErr == nil && err != nil {
		return errors.Join(errStorage, err)
	}
	return extractErr
}
