package kvm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jetkvm/kvm/internal/imagedownload"
	"github.com/jetkvm/kvm/internal/sync"
)

// Network virtual media: an image on an SMB share. "cifs" mounts the share
// with the kernel client and serves the image from it; "smb" copies the image
// to JetKVM storage with smbclient and mounts the copy. The tools come with
// the firmware or a /userdata add-on. No shell is used, and the login only
// reaches the tools in a 0600 file, never on a command line.

const (
	Network VirtualMediaSource = "Network"

	netMountDir   = "/tmp/jetkvm-netmount"
	netMountPoint = netMountDir + "/media"
	netToolLimit  = 30 * time.Second
	netPassMask   = "********" // as for the MQTT password
)

var (
	mountCIFSTools = []string{"/usr/sbin/mount.cifs", "/sbin/mount.cifs", "/userdata/cifs/mount.cifs"}
	cifsModules    = []string{"/oem/usr/ko/cifs.ko", "/userdata/cifs/cifs.ko"}
	smbClientTools = []string{"/usr/bin/smbclient", "/userdata/samba/smbclient"}

	netServerPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]*[A-Za-z0-9])?$`)
	smbLsLine        = regexp.MustCompile(`^  (.+?)\s+[ADHNRSV]*\s+(\d+)\s+\w{3} \w{3}\s+\d{1,2} [\d:]{8} \d{4}$`)
	mountErrors      = map[string]string{"(13)": "wrong username or password", "(2)": "share or file not found",
		"(112)": "server not reachable", "(115)": "server not reachable", "(22)": "the server refused the mount options"}

	// netMountMutex serialises network mounts and copies, so the slow tools
	// never run under virtualMediaStateMutex. Lock order: netMountMutex,
	// then virtualMediaStateMutex.
	netMountMutex sync.Mutex
	netCopy       NetworkCopyState
	netCopyCancel context.CancelFunc
)

type NetMountSettings struct {
	Protocol        string `json:"protocol"` // "cifs" or "smb"
	Server          string `json:"server"`
	Share           string `json:"share"`
	Path            string `json:"path"` // of the image, inside the share
	Domain          string `json:"domain"`
	Username        string `json:"username"`
	Password        string `json:"password"`
	SaveCredentials bool   `json:"saveCredentials"`
}

type NetworkCopyState struct {
	Status   imagedownload.Status `json:"status"`
	Filename string               `json:"filename"`
	Received int64                `json:"received"`
	Total    int64                `json:"total"`
	Error    string               `json:"error,omitempty"`
}

func firstExisting(paths []string) string {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func cifsLoaded() bool {
	data, _ := os.ReadFile("/proc/filesystems")
	return strings.Contains(string(data), "\tcifs\n")
}

// rpcGetNetworkMountSupport says which protocols this firmware can use.
func rpcGetNetworkMountSupport() (map[string]bool, error) {
	return map[string]bool{
		"cifs": firstExisting(mountCIFSTools) != "" && (cifsLoaded() || firstExisting(cifsModules) != ""),
		"smb":  firstExisting(smbClientTools) != "",
	}, nil
}

func networkMountSupported() bool {
	support, _ := rpcGetNetworkMountSupport()
	return support["cifs"] || support["smb"]
}

func rpcGetNetworkMountSettings() (*NetMountSettings, error) {
	s := NetMountSettings{Protocol: "cifs"}
	if config.NetworkMount != nil {
		s = *config.NetworkMount
	}
	if s.Password != "" {
		s.Password = netPassMask
	}
	return &s, nil
}

// checkNetworkSettings validates what the user typed and swaps the password
// mask for the saved password, only for the very share it was saved for.
func checkNetworkSettings(s *NetMountSettings) error {
	s.Server, s.Share = strings.TrimSpace(s.Server), strings.TrimSpace(s.Share)
	if s.Protocol != "cifs" && s.Protocol != "smb" {
		return fmt.Errorf("unknown protocol %q", s.Protocol)
	}
	if !netServerPattern.MatchString(s.Server) || len(s.Server) > 253 {
		return errors.New("server must be a host name or IP address")
	}
	// mount.cifs joins share, username and domain into one comma-separated
	// option string unescaped, so a comma could add options such as ip=.
	for name, v := range map[string]string{"share": s.Share, "username": s.Username, "domain": s.Domain} {
		if strings.ContainsAny(v, `,/\"`) || strings.IndexFunc(v, isControlRune) >= 0 || len(v) > 128 {
			return fmt.Errorf("%s must not contain commas, slashes, quotes or control characters", name)
		}
	}
	if s.Share == "" {
		return errors.New("share is required")
	}
	if strings.IndexFunc(s.Password, isControlRune) >= 0 {
		return errors.New("password must not contain control characters")
	}
	clean, err := cleanSharePath(s.Path)
	if err != nil {
		return err
	}
	s.Path = clean
	if s.Password == netPassMask {
		saved := config.NetworkMount
		if saved == nil || saved.Password == "" || !strings.EqualFold(saved.Server, s.Server) ||
			saved.Share != s.Share || saved.Username != s.Username || saved.Domain != s.Domain {
			return errors.New("enter the password again: the saved one is for another share or user")
		}
		s.Password = saved.Password
	}
	return nil
}

func isControlRune(r rune) bool { return r < 0x20 || r == 0x7f }

// cleanSharePath makes an image path inside the share relative, with /
// separators. Quotes and semicolons are smbclient command syntax.
func cleanSharePath(p string) (string, error) {
	if strings.ContainsAny(p, `";`) || strings.IndexFunc(p, isControlRune) >= 0 {
		return "", errors.New("path must not contain quotes, semicolons or control characters")
	}
	var parts []string
	for _, part := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		if part == ".." {
			return "", errors.New("path must not contain ..")
		}
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	clean := strings.Join(parts, "/")
	if ext := strings.ToLower(path.Ext(clean)); ext != ".iso" && ext != ".img" {
		return "", errors.New("path must name an .iso or .img file")
	}
	return clean, nil
}

// saveNetworkSettings keeps the share after a mount that worked, and the
// login only when asked to.
func saveNetworkSettings(s NetMountSettings) {
	if !s.SaveCredentials {
		s.Username, s.Password = "", ""
	}
	config.NetworkMount = &s
	if err := SaveConfig(); err != nil {
		logger.Warn().Err(err).Msg("failed to save the network share")
	}
}

// runNetTool runs a tool in its own process group, so a timeout or a cancel
// also stops what it forks (mount.cifs does), and an app restart stops it.
func runNetTool(ctx context.Context, s NetMountSettings, tool string, args func(cred string) []string) (string, error) {
	cred := ""
	if s.Username != "" {
		if err := os.MkdirAll(netMountDir, 0o700); err != nil {
			return "", err
		}
		f, err := os.CreateTemp(netMountDir, ".cred-*") // 0600
		if err != nil {
			return "", err
		}
		defer os.Remove(f.Name())
		_, err = fmt.Fprintf(f, "username=%s\npassword=%s\ndomain=%s\n", s.Username, s.Password, s.Domain)
		if err = errors.Join(err, f.Close()); err != nil {
			return "", err
		}
		cred = f.Name()
	}
	cmd := exec.CommandContext(ctx, tool, args(cred)...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/tmp"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", fmt.Errorf("%s stopped: %w", filepath.Base(tool), context.Cause(ctx))
	}
	if err != nil {
		return "", fmt.Errorf("%s failed: %s", filepath.Base(tool), toolMessage(string(out), err))
	}
	return string(out), nil
}

// toolMessage picks the line that says what went wrong: mount.cifs always
// ends with a pointer to its manual page.
func toolMessage(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "mount error") {
			for code, text := range mountErrors {
				if strings.Contains(l, code) {
					return text
				}
			}
			return l
		}
	}
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}

func unmountNetworkShare() {
	// Lazy, so a share that went away cannot hang the eject.
	if err := syscall.Unmount(netMountPoint, syscall.MNT_DETACH); err != nil && !errors.Is(err, syscall.EINVAL) {
		logger.Warn().Err(err).Msg("failed to unmount the network share")
	}
}

func rpcMountWithNetwork(s NetMountSettings, mode VirtualMediaMode) error {
	if err := mountNetworkImage(s, mode); err != nil {
		return err
	}
	if mqttManager != nil {
		mqttManager.publishVirtualMediaState()
	}
	return nil
}

func mountNetworkImage(s NetMountSettings, mode VirtualMediaMode) error {
	if err := checkNetworkSettings(&s); err != nil {
		return err
	}
	if s.Protocol != "cifs" {
		return errors.New("SMB images are copied to storage first (startNetworkCopy)")
	}
	tool := firstExisting(mountCIFSTools)
	if tool == "" {
		return errors.New("mount.cifs is not part of this firmware")
	}
	netMountMutex.Lock()
	defer netMountMutex.Unlock()
	if state, _ := rpcGetVirtualMediaState(); state != nil {
		return errors.New("another virtual media is already mounted")
	}
	if !cifsLoaded() {
		_ = exec.Command("modprobe", "cifs").Run()
		for _, m := range []string{"libarc4", "md4", "sha512_generic", "cifs"} {
			_ = exec.Command("insmod", "/userdata/cifs/"+m+".ko").Run() // the add-on; errors if loaded
		}
	}
	if err := os.MkdirAll(netMountPoint, 0o700); err != nil {
		return err
	}
	unmountNetworkShare() // a share left by a crash would stack under the new one
	opts := "soft,nounix,noserverino,"
	if mode == CDROM {
		opts += "ro"
	} else {
		opts += "rw"
	}
	ctx, cancel := context.WithTimeout(context.Background(), netToolLimit)
	defer cancel()
	_, err := runNetTool(ctx, s, tool, func(cred string) []string {
		if cred == "" {
			return []string{"//" + s.Server + "/" + s.Share, netMountPoint, "-o", opts + ",guest"}
		}
		return []string{"//" + s.Server + "/" + s.Share, netMountPoint, "-o", opts + ",credentials=" + cred}
	})
	if err != nil {
		unmountNetworkShare() // a mount can still finish as it is stopped
		return err
	}

	virtualMediaStateMutex.Lock()
	defer virtualMediaStateMutex.Unlock()
	image := filepath.Join(netMountPoint, s.Path)
	info, err := os.Lstat(image)
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file (links are not followed)")
	}
	if err == nil {
		err = setNetworkMassStorage(image, mode)
	}
	if err != nil {
		unmountNetworkShare()
		return fmt.Errorf("failed to mount %s: %w", s.Path, err)
	}
	currentVirtualMediaState = &VirtualMediaState{Source: Network, Mode: mode,
		Filename: path.Base(s.Path), URL: "//" + s.Server + "/" + s.Share + "/" + s.Path, Size: info.Size()}
	saveNetworkSettings(s)
	return nil
}

// setNetworkMassStorage hands the image to the gadget and then checks the file
// the kernel opened, so a server that swaps the image for a symlink between
// the check and the open cannot expose a file outside the share.
func setNetworkMassStorage(image string, mode VirtualMediaMode) error {
	if err := ejectMassStorageImage(); err != nil {
		return err
	}
	if err := setMassStorageMode(mode == CDROM); err != nil {
		return err
	}
	if err := gadget.SetMassStorageImage(image); err != nil {
		return err
	}
	lun, err := gadget.GetPath("mass_storage_lun0")
	if err == nil {
		var opened []byte
		opened, err = os.ReadFile(filepath.Join(lun, "file"))
		if err == nil && strings.TrimSpace(string(opened)) != image {
			err = errors.New("the image changed while it was opened")
		}
	}
	if err != nil {
		_ = ejectMassStorageImage()
	}
	return err
}

func rpcGetNetworkCopyState() (NetworkCopyState, error) {
	netMountMutex.Lock()
	defer netMountMutex.Unlock()
	return netCopy, nil
}

func rpcCancelNetworkCopy() error {
	netMountMutex.Lock()
	defer netMountMutex.Unlock()
	if netCopyCancel != nil {
		netCopyCancel()
	}
	return nil
}

// errIfNetworkCopying refuses to touch the file a copy is writing. It is
// called under virtualMediaStateMutex, so it must not take netMountMutex.
func errIfNetworkCopying(filename string) error {
	if name := netCopyFile.Load(); name != nil && filename == *name+imagedownload.IncompleteSuffix {
		return errors.New("this file is being copied from a network share; cancel the copy first")
	}
	return nil
}

// rpcStartNetworkCopy copies an image from an SMB share into JetKVM storage
// and mounts it when done, so it mounts even if the dialog was closed.
func rpcStartNetworkCopy(s NetMountSettings, mode VirtualMediaMode) (NetworkCopyState, error) {
	if err := checkNetworkSettings(&s); err != nil {
		return NetworkCopyState{}, err
	}
	tool := firstExisting(smbClientTools)
	name := path.Base(s.Path)
	if tool == "" {
		return NetworkCopyState{}, errors.New("smbclient is not part of this firmware")
	}
	if err := imagedownload.ValidateFilename(name); err != nil {
		return NetworkCopyState{}, err
	}
	if err := initImagesFolder(); err != nil {
		return NetworkCopyState{}, err
	}
	if _, err := os.Stat(filepath.Join(imagesFolder, name)); err == nil {
		return NetworkCopyState{}, fmt.Errorf("%s is already in JetKVM storage", name)
	}
	if err := errIfStorageBusy(name); err != nil {
		return NetworkCopyState{}, err
	}

	netMountMutex.Lock()
	defer netMountMutex.Unlock()
	if netCopy.Status == imagedownload.StatusDownloading {
		return netCopy, errors.New("another copy is in progress")
	}
	remote := strings.ReplaceAll(s.Path, "/", `\`)
	total, err := smbFileSize(s, tool, remote)
	if err != nil {
		return NetworkCopyState{}, err
	}
	if space, err := rpcGetStorageSpace(); err == nil && space.BytesFree < total {
		return NetworkCopyState{}, fmt.Errorf("not enough free storage: %s needed", strconv.FormatInt(total, 10))
	}
	ctx, cancel := context.WithCancel(context.Background())
	netCopyCancel = cancel
	netCopy = NetworkCopyState{Status: imagedownload.StatusDownloading, Filename: name, Total: total}
	netCopyFile.Store(&name)
	go runNetworkCopy(ctx, s, tool, remote, name, mode)
	return netCopy, nil
}

// netCopyFile is the name being copied, readable without netMountMutex.
var netCopyFile atomic.Pointer[string]

// errIfStorageBusy refuses a name that an upload, download or copy is writing.
func errIfStorageBusy(name string) error {
	partial := name + imagedownload.IncompleteSuffix
	if imageDownloader.ActiveFilename() == name {
		return errors.New("this file is being downloaded")
	}
	pendingUploadsMutex.Lock()
	defer pendingUploadsMutex.Unlock()
	for _, p := range pendingUploads {
		if filepath.Base(p.File.Name()) == partial {
			return errors.New("an upload of this file is in progress")
		}
	}
	return errIfNetworkCopying(partial)
}

func smbFileSize(s NetMountSettings, tool, remote string) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), netToolLimit)
	defer cancel()
	out, err := runNetTool(ctx, s, tool, func(cred string) []string {
		return smbClientArgs(s, cred, `ls "`+remote+`"`)
	})
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		if m := smbLsLine.FindStringSubmatch(line); m != nil && m[1] == path.Base(s.Path) {
			return strconv.ParseInt(m[2], 10, 64)
		}
	}
	return 0, fmt.Errorf("%s was not found on the share", s.Path)
}

func smbClientArgs(s NetMountSettings, cred, command string) []string {
	if cred == "" {
		return []string{"//" + s.Server + "/" + s.Share, "-N", "-c", command}
	}
	return []string{"//" + s.Server + "/" + s.Share, "-A", cred, "-c", command}
}

func runNetworkCopy(ctx context.Context, s NetMountSettings, tool, remote, name string, mode VirtualMediaMode) {
	partial := filepath.Join(imagesFolder, name+imagedownload.IncompleteSuffix)
	done := make(chan struct{})
	go func() { // progress, from the size of the partial file
		for {
			select {
			case <-done:
				return
			case <-time.After(time.Second):
				if info, err := os.Stat(partial); err == nil {
					setNetworkCopy(func(c *NetworkCopyState) { c.Received = info.Size() })
				}
			}
		}
	}()
	// The local name passed ValidateFilename, so it has no quotes.
	_, err := runNetTool(ctx, s, tool, func(cred string) []string {
		return smbClientArgs(s, cred, `get "`+remote+`" "`+partial+`"`)
	})
	close(done)
	if err == nil {
		err = os.Rename(partial, filepath.Join(imagesFolder, name))
	}
	if err == nil {
		saveNetworkSettings(s)
		err = rpcMountWithStorage(name, mode)
	} else {
		os.Remove(partial)
	}
	netCopyFile.Store(nil)
	setNetworkCopy(func(c *NetworkCopyState) {
		c.Status, netCopyCancel = imagedownload.StatusDone, nil
		if err != nil {
			c.Status, c.Error = imagedownload.StatusFailed, err.Error()
			if ctx.Err() != nil {
				c.Status = imagedownload.StatusCancelled
			}
		}
	})
}

// setNetworkCopy changes the copy state and tells the UI, after unlocking.
func setNetworkCopy(change func(*NetworkCopyState)) {
	netMountMutex.Lock()
	change(&netCopy)
	state := netCopy
	netMountMutex.Unlock()
	if session := currentSession; session != nil {
		writeJSONRPCEvent("networkCopyState", state, session)
	}
}

// redactRPCParams keeps share passwords out of the RPC log.
func redactRPCParams(params map[string]any) any {
	settings, ok := params["settings"].(map[string]any)
	if !ok || settings["password"] == nil {
		return params
	}
	redacted := maps.Clone(params)
	redacted["settings"] = maps.Clone(settings)
	redacted["settings"].(map[string]any)["password"] = "[redacted]"
	return redacted
}
