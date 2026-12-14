package hostagent

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strings"

	"github.com/sivert-io/cs2-server-manager/src/internal/readyup"
)

// Backend is the machine: what the csm package does for the agent. Every
// method must be safe to call from several goroutines; the agent serializes
// the heavy jobs (create, updates, remove) itself.
type Backend interface {
	// Servers lists every server-N with its process and Ready Up state.
	// Server numbers are 1-based and contiguous as csm lays them out.
	Servers(ctx context.Context) ([]ServerState, error)
	// Host returns the machine facts of host.inventory.
	Host(ctx context.Context) (HostFacts, error)

	Start(ctx context.Context, server int, launchMode string) error
	// Stop asks the server to quit and kills it after grace.
	Stop(ctx context.Context, server int, graceS int) error
	Restart(ctx context.Context, server int) error

	// CreateServer provisions the next server-N. beforeStart runs after the
	// files are in place and before the server is started (config.json is
	// written there). It returns the new server's number and csm's log.
	CreateServer(ctx context.Context, beforeStart func(serverDir string) error) (int, string, error)
	// RemoveLastServer deletes the highest-numbered server.
	RemoveLastServer(ctx context.Context) (string, error)

	// UpdateGame runs SteamCMD and syncs the listed servers (nil = all).
	UpdateGame(ctx context.Context, servers []int, progress func(step string)) (string, error)
	// InstallReadyUp installs a Ready Up bundle into one server's folder.
	InstallReadyUp(ctx context.Context, server int, plan ReadyUpPlan) (string, error)

	// SetUpdatesHold sets csm's update hold (on | off | auto).
	SetUpdatesHold(mode string) error

	// LogFile is the file behind a log source (console/readyup need a server).
	LogFile(server int, source string) (string, error)

	// ChownToCS2User hands a file csm wrote to the CS2 user (no-op when csm
	// already runs as that user).
	ChownToCS2User(path string) error
}

// FirstServerCreator is an optional Backend extension: a host that can create
// its first server from the platform (csm instance mode) reports the game
// port that server gets. ok=false keeps the "run the install wizard" answer.
// ConsoleNoter is an optional Backend capability: a line in a server's own console log (the one
// `csm logs` and the instance's console.log show), for what csm did to it and why.
type ConsoleNoter interface {
	NoteConsole(server int, line string)
}

type FirstServerCreator interface {
	FirstServerGamePort() (port int, ok bool)
}

// FirstServersBootstrapper is an optional Backend extension: a server-N host
// with no servers yet installs its first `count` servers the way the csm
// install wizard does (the game, the servers, the plugin stack), so
// server.create works on a machine that was only linked (issue #108). It
// returns the server numbers it created and started.
// MasterPrefetcher is an optional Backend extension: download the game when the host has
// none yet, so a freshly linked machine is ready for its first server. The agent runs it
// once, in the background, when it starts.
type MasterPrefetcher interface {
	PrefetchMaster(ctx context.Context, logf func(format string, args ...any)) error
}

type FirstServersBootstrapper interface {
	BootstrapFirstServers(ctx context.Context, count int, beforeStart func(serverDir string) error, progress func(step string, pct int)) ([]int, string, error)
	// FirstServersGamePort is the game port server-1 gets.
	FirstServersGamePort() int
}

// ReadyUpCurrentChecker is an optional Backend extension: a server that
// already runs the planned Ready Up (csm instance mode: the shared layer has
// it and the instance is mounted on that layer) needs no install, so the
// agent leaves it alone instead of stopping and restarting it.
type ReadyUpCurrentChecker interface {
	ReadyUpCurrent(server int, plan ReadyUpPlan) (current bool, why string)
}

// ReadyUpBundleChooser is an optional Backend extension: the bundle to
// install when host.update_plugins asks for `requested`. csm instance mode
// shares one Ready Up layer between all servers and builds it with the full
// bundle, so the platform's default (essentials) does not shrink it.
type ReadyUpBundleChooser interface {
	ReadyUpBundleFor(requested string) string
}

// LicenseAnswerAdopter takes the Ready Up license use the platform's admin
// accepted (accept_license on server.create and host.update_plugins) when
// the host has no answer of its own. It reports whether it saved one.
type LicenseAnswerAdopter interface {
	AdoptLicenseAnswer(use string) (bool, error)
}

// PlatformLicenseReceiver takes the platform's license (host.license) for
// the servers that platform owns on this host.
type PlatformLicenseReceiver interface {
	ReceivePlatformLicense(lic LicenseCmd) error
}

// HostFacts are the machine parts of host.inventory.
type HostFacts struct {
	Hostname  string
	OS        string
	Resources Resources
	CS2       CS2Facts
	// License is which license this host's servers run under; nil without a key.
	License *InvLicense
}

// InvLicense is host.inventory.license: whether this host runs under a
// license of its own (a hosting provider's `csm license set`), so the
// platform leaves its servers out of the platform's own count, and the cap
// the host set for the platform (`csm license cap`).
type InvLicense struct {
	Own       bool   `json:"own"`
	LicenseID string `json:"license_id,omitempty"`
	Cap       *int   `json:"cap,omitempty"`
}

// Resources is host.inventory.resources.
type Resources struct {
	CPUs      int        `json:"cpus"`
	Load1     float64    `json:"load1"`
	RAMMB     int64      `json:"ram_mb"`
	RAMFreeMB int64      `json:"ram_free_mb"`
	Disk      []DiskInfo `json:"disk"`
}

// DiskInfo is one mount.
type DiskInfo struct {
	Mount   string  `json:"mount"`
	TotalGB float64 `json:"total_gb"`
	FreeGB  float64 `json:"free_gb"`
}

// CS2Facts is host.inventory.cs2.
type CS2Facts struct {
	MasterBuild int64 `json:"master_build"`
	// MasterPatch is PatchVersion ("1.41.8.9") of the CS2 install new
	// servers run, the unit Steam's UpToDateCheck takes. The platform asks
	// Steam with it and sends host.update_game when it is behind.
	MasterPatch     string `json:"master_patch,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	UpdatesHold     string `json:"updates_hold"`
}

// ServerState is one server as the backend sees it.
type ServerState struct {
	Number     int
	Dir        string
	GamePort   int
	TVPort     int
	StatusPort int
	Running    bool
	// Updating is csm's own UPDATING marker.
	Updating   bool
	PID        int
	StartedAt  int64
	CPUPct     *float64
	RSSMB      *int64
	CS2Build   int64
	LaunchArgs []string

	// ReadyUp
	ReadyUpInstalled string // version, "unknown" when installed without an answer, "" = not installed
	ReadyUpPresent   bool   // status.json exists: Ready Up runs (or ran) here
	InstallID        string
	ServerID         string
	Health           string // ok | failing | no_response | not_running
	Phase            string
	// UpdateSafe is nil when Ready Up gave no verdict.
	UpdateSafe *bool
	// Busy describes a server with update_safe=false for messages.
	Busy string
}

// ReadyUpPlan says where a Ready Up bundle comes from (see readyup_bundle.go).
type ReadyUpPlan struct {
	// Component is the install.sh bundle name: essentials or full.
	Component string
	// Version is the release tag for install.sh --version (empty with Zip).
	Version string
	// Zip is a local bundle zip for install.sh --zip.
	Zip string
	// Installer is a local copy of Ready Up's install.sh.
	Installer string
	// AcceptLicense is passed as --accept-license=… when set.
	AcceptLicense string
}

// --- fleet link (Ready Up config.json) ---------------------------------------

// FleetConfigPath is Ready Up's settings file of a server-N directory; the
// fleet link is its "fleet" plugin section (FLEET.md §4.1 B).
func FleetConfigPath(serverDir string) string { return readyup.ConfigPath(serverDir) }

// csm owns these keys of the fleet section; every other key is the operator's.
// csmPublicAddrKey remembers the public_addr csm wrote, so a later address
// change replaces it and an operator's own (`ru config set fleet.public_addr`)
// stays.
const csmPublicAddrKey = "csm_public_addr"

// ApplyFleetLink sets url, enroll_key and (when set) insecure_dev / ca_file in
// the fleet section, and public_addr (the address players connect to) unless
// the operator set their own. Without public_addr the platform falls back to
// the address the server's link comes from, which behind a proxy or tunnel is
// another machine. Reports whether anything changed.
func ApplyFleetLink(c *readyup.Config, platformURL, enrollKey string, insecure bool, caFile, publicAddr string) bool {
	before := fleetSection(c)
	c.SetPlugin("fleet", "url", platformURL)
	c.SetPlugin("fleet", "enroll_key", enrollKey)
	c.SetPlugin("fleet", "enroll_code", "")
	insecureVal := ""
	if insecure {
		insecureVal = "1"
	}
	c.SetPlugin("fleet", "insecure_dev", insecureVal)
	c.SetPlugin("fleet", "ca_file", strings.TrimSpace(caFile))
	setCSMPublicAddr(c, publicAddr)
	return fleetSection(c) != before
}

// setCSMPublicAddr writes addr as public_addr when there is none or the one
// there is csm's own.
func setCSMPublicAddr(c *readyup.Config, addr string) {
	addr = strings.TrimSpace(addr)
	cur := c.Plugin("fleet", "public_addr")
	if addr == "" || (cur != "" && cur != c.Plugin("fleet", csmPublicAddrKey)) {
		return
	}
	c.SetPlugin("fleet", "public_addr", addr)
	c.SetPlugin("fleet", csmPublicAddrKey, addr)
}

func fleetSection(c *readyup.Config) string {
	b, _ := json.Marshal(c.Plugins["fleet"])
	return string(b)
}

// MachineAddress is this machine's primary IPv4 address: the source of its
// main-table default route, on an interface that is not a VPN, or "" when it
// cannot tell. Not `ip route get 1.1.1.1`: WireGuard's policy routing sends
// that through the tunnel, and players got the VPN address (fresh-install
// test 2026-10-14: 10.2.0.2 instead of the LAN's 192.168.50.196). A var so
// tests can pin it.
var MachineAddress = func() string {
	if out, err := exec.Command("ip", "-4", "route", "show", "default").CombinedOutput(); err == nil {
		if addr := defaultRouteAddress(string(out), interfaceIPv4); addr != "" {
			return addr
		}
	}
	if out, err := exec.Command("ip", "-4", "route", "get", "1.1.1.1").CombinedOutput(); err == nil {
		fields := strings.Fields(string(out))
		for i, f := range fields {
			if f == "src" && i+1 < len(fields) {
				if ip := net.ParseIP(fields[i+1]); ip != nil && ip.To4() != nil && !ip.IsLoopback() {
					return ip.String()
				}
			}
		}
	}
	return ""
}

// vpnInterface reports interface names of tunnels and VPNs (their address
// is not where players reach the machine).
func vpnInterface(dev string) bool {
	for _, p := range []string{"wg", "tun", "tap", "tailscale", "zt", "ppp", "nordlynx", "proton"} {
		if strings.HasPrefix(dev, p) {
			return true
		}
	}
	return false
}

// defaultRouteAddress picks, from `ip -4 route show default`, the first
// default route not on a VPN interface: its src, else that interface's
// IPv4 address (addrOf).
func defaultRouteAddress(routes string, addrOf func(dev string) string) string {
	for _, line := range strings.Split(routes, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "default" {
			continue
		}
		dev, src := "", ""
		for i := 0; i+1 < len(fields); i++ {
			switch fields[i] {
			case "dev":
				dev = fields[i+1]
			case "src":
				src = fields[i+1]
			}
		}
		if dev == "" || vpnInterface(dev) {
			continue
		}
		if ip := net.ParseIP(src); ip != nil && ip.To4() != nil && !ip.IsLoopback() {
			return ip.String()
		}
		if a := addrOf(dev); a != "" {
			return a
		}
	}
	return ""
}

// interfaceIPv4 is an interface's first IPv4 address, or "".
func interfaceIPv4(dev string) string {
	ifc, err := net.InterfaceByName(dev)
	if err != nil {
		return ""
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			return n.IP.String()
		}
	}
	return ""
}

// RefreshFleetAddress rewrites the public_addr csm wrote in a server's
// config.json when the machine's address changed; an operator's own
// public_addr is left alone. True when the file changed (Ready Up reads it
// when the server starts).
func RefreshFleetAddress(serverDir, addr string, chown func(string) error) (bool, error) {
	addr = strings.TrimSpace(addr)
	path := FleetConfigPath(serverDir)
	if addr == "" {
		return false, nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return readyup.UpdateConfig(path, "", chown, func(c *readyup.Config) bool {
		mine := c.Plugin("fleet", csmPublicAddrKey)
		if mine == "" || c.Plugin("fleet", "public_addr") != mine || mine == addr {
			return false
		}
		setCSMPublicAddr(c, addr)
		return true
	})
}

// WriteFleetConfig writes (or updates) the fleet link in a server's
// config.json, mode 0600, so Ready Up self-enrolls on its next start. Other
// settings in the file are kept. chown hands the file to the CS2 user.
func WriteFleetConfig(serverDir, platformURL, enrollKey string, insecure bool, caFile string, chown func(string) error) error {
	if !IsFleetKey(enrollKey) {
		return errNoKey
	}
	addr := MachineAddress()
	_, err := readyup.UpdateConfig(FleetConfigPath(serverDir), "", chown, func(c *readyup.Config) bool {
		return ApplyFleetLink(c, platformURL, enrollKey, insecure, caFile, addr)
	})
	return err
}

type fleetCfgError string

func (e fleetCfgError) Error() string { return string(e) }

const errNoKey = fleetCfgError("no fleet enrollment key: link the host with a key (csm link <url> rfk_…) or send enroll_key")
