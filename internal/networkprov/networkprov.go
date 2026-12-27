// Package networkprov changes the address of the appliance on trial. It is
// used only by the narrow root helper urbackupos-network; the unprivileged
// server uses Normalize and Digest alone.
//
// Lockout safety: NetworkManager itself holds a checkpoint with a rollback
// timer, so the old state returns even if the helper dies. The trial profile
// lives below /run and is gone after a restart. Only Confirm makes it last.
package networkprov

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// addressTries bounds the wait for the address after activation; tests shorten
// the pause.
const addressTries = 10

var addressPause = 500 * time.Millisecond

// Runner runs one fixed command. The helper maps names to absolute paths.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

const (
	ModeDHCP   = "dhcp"
	ModeStatic = "static"
	// TrialSeconds is how long a change lives without confirmation, counted
	// from the moment the new address is up.
	TrialSeconds = 120
	// activation bounds how long the new profile may take to come up; the
	// checkpoint covers it on top of the trial.
	activationSeconds = 45
	maxDNS            = 3
	profilePrefix     = "ubos-"
	profileSuffix     = ".nmconnection"
)

// Config is the address setup of the one management interface.
type Config struct {
	Interface string   `json:"interface"`
	Mode      string   `json:"mode"`
	Address   string   `json:"address,omitempty"` // with prefix length
	Gateway   string   `json:"gateway,omitempty"`
	DNS       []string `json:"dns,omitempty"`
}

var interfaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

// Normalize validates the setup and returns its canonical form.
func Normalize(c Config) (Config, error) {
	if !interfaceName.MatchString(c.Interface) || c.Interface == "lo" {
		return Config{}, errors.New("invalid interface")
	}
	out := Config{Interface: c.Interface, Mode: c.Mode}
	switch c.Mode {
	case ModeDHCP:
		if c.Address != "" || c.Gateway != "" || len(c.DNS) != 0 {
			return Config{}, errors.New("dhcp takes no addresses")
		}
		return out, nil
	case ModeStatic:
	default:
		return Config{}, errors.New("unknown mode")
	}
	prefix, err := netip.ParsePrefix(c.Address)
	if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() || prefix.Bits() < 8 || prefix.Bits() > 30 || !hostAddress(prefix, prefix.Addr()) {
		return Config{}, errors.New("address must be a private IPv4 host address with a prefix from /8 to /30")
	}
	out.Address = prefix.String()
	if c.Gateway != "" {
		gateway, err := netip.ParseAddr(c.Gateway)
		if err != nil || !gateway.Is4() || gateway == prefix.Addr() || !hostAddress(prefix, gateway) {
			return Config{}, errors.New("gateway must be another host in the same network")
		}
		out.Gateway = gateway.String()
	}
	if len(c.DNS) > maxDNS {
		return Config{}, errors.New("up to three DNS servers")
	}
	seen := map[netip.Addr]bool{}
	for _, value := range c.DNS {
		server, err := netip.ParseAddr(value)
		if err != nil || !server.Is4() || server.IsUnspecified() || server.IsLoopback() || server.IsMulticast() || server.IsLinkLocalUnicast() || server == netip.AddrFrom4([4]byte{255, 255, 255, 255}) || seen[server] {
			return Config{}, errors.New("invalid DNS server")
		}
		seen[server] = true
		out.DNS = append(out.DNS, server.String())
	}
	return out, nil
}

// hostAddress says whether addr is a usable host of the network, not its
// network or broadcast address.
func hostAddress(prefix netip.Prefix, addr netip.Addr) bool {
	if !prefix.Contains(addr) || addr == prefix.Masked().Addr() {
		return false
	}
	raw := addr.As4()
	host := uint32(raw[0])<<24 | uint32(raw[1])<<16 | uint32(raw[2])<<8 | uint32(raw[3])
	mask := uint32(1)<<(32-prefix.Bits()) - 1
	return host&mask != mask
}

// Digest binds a confirmation to exactly one setup.
func Digest(c Config) string {
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Keyfile is the NetworkManager profile of a normalized setup. Its priority
// beats the automatic DHCP profile of NetworkManager. may-fail=false: otherwise
// IPv6 alone counts as connected and "up" returns before the IPv4 address is
// there. autoconnect-retries=0 keeps trying when DHCP answers late.
func Keyfile(c Config, uuid string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "[connection]\nid=ubos-management\nuuid=%s\ntype=ethernet\ninterface-name=%s\nautoconnect=true\nautoconnect-priority=100\nautoconnect-retries=0\n\n[ipv4]\nmay-fail=false\n", uuid, c.Interface)
	if c.Mode == ModeDHCP {
		b.WriteString("method=auto\n")
	} else {
		fmt.Fprintf(&b, "method=manual\naddress1=%s\n", c.Address)
		if c.Gateway != "" {
			fmt.Fprintf(&b, "gateway=%s\n", c.Gateway)
		}
		if len(c.DNS) != 0 {
			fmt.Fprintf(&b, "dns=%s;\n", strings.Join(c.DNS, ";"))
		}
	}
	b.WriteString("\n[ipv6]\nmethod=auto\n")
	return []byte(b.String())
}

func newUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6], raw[8] = raw[6]&0x0f|0x40, raw[8]&0x3f|0x80
	h := hex.EncodeToString(raw[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// WriteProfile puts the setup into the NetworkManager directory below /run as
// the only profile of this package there. At system start it runs before
// NetworkManager.
func WriteProfile(dir string, c Config) (uuid string, err error) {
	if uuid, err = newUUID(); err != nil {
		return "", errors.New("generate profile id")
	}
	if err = writeProfile(dir, c, uuid); err != nil {
		return "", err
	}
	dropProfiles(dir, uuid)
	return uuid, nil
}

func profilePath(dir, uuid string) string {
	return filepath.Join(dir, profilePrefix+uuid+profileSuffix)
}

func writeProfile(dir string, c Config, uuid string) error {
	// NetworkManager only reads profiles that nobody else can read.
	f, err := os.OpenFile(profilePath(dir, uuid), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("create network profile")
	}
	_, writeErr := f.Write(Keyfile(c, uuid))
	if closeErr := f.Close(); writeErr != nil || closeErr != nil {
		return errors.New("write network profile")
	}
	return nil
}

func profiles(dir string) []string {
	paths, _ := filepath.Glob(filepath.Join(dir, profilePrefix+"*"+profileSuffix))
	var out []string
	for _, path := range paths {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), profilePrefix), profileSuffix))
	}
	return out
}

func dropProfiles(dir, keep string) {
	for _, uuid := range profiles(dir) {
		if uuid != keep {
			_ = os.Remove(profilePath(dir, uuid))
		}
	}
}

// Trial is what Confirm and Revert need; the helper keeps it root-only.
type Trial struct {
	Config     Config `json:"config"`
	UUID       string `json:"uuid"`
	Checkpoint string `json:"checkpoint"`
	Address    string `json:"address"` // the address that is up now
}

const (
	nmService = "org.freedesktop.NetworkManager"
	nmPath    = "/org/freedesktop/NetworkManager"
)

var (
	devicePath     = regexp.MustCompile(`^/org/freedesktop/NetworkManager/Devices/[0-9]{1,9}$`)
	checkpointPath = regexp.MustCompile(`^/org/freedesktop/NetworkManager/Checkpoint/[0-9]{1,9}$`)
)

func call(ctx context.Context, r Runner, args ...string) ([]byte, error) {
	return r.Run(ctx, "busctl", append([]string{"--json=short", "call", nmService, nmPath, nmService}, args...)...)
}

func objectPath(out []byte, want *regexp.Regexp) (string, error) {
	var reply struct {
		Data []string `json:"data"`
	}
	if json.Unmarshal(out, &reply) != nil || len(reply.Data) != 1 || !want.MatchString(reply.Data[0]) {
		return "", errors.New("unexpected answer from NetworkManager")
	}
	return reply.Data[0], nil
}

// Start brings the setup up on trial. On every error the checkpoint is rolled
// back at once; if even that fails, its timer does it.
func Start(ctx context.Context, r Runner, dir string, c Config) (trial Trial, err error) {
	if c, err = Normalize(c); err != nil {
		return trial, err
	}
	out, err := call(ctx, r, "GetDeviceByIpIface", "s", c.Interface)
	if err != nil {
		return trial, errors.New("network interface unknown")
	}
	device, err := objectPath(out, devicePath)
	if err != nil {
		return trial, err
	}
	// Flag 2: a rollback also deletes connections created since.
	out, err = call(ctx, r, "CheckpointCreate", "aouu", "1", device, fmt.Sprint(TrialSeconds+activationSeconds), "2")
	if err != nil {
		return trial, errors.New("another network change is still on trial")
	}
	trial = Trial{Config: c}
	if trial.Checkpoint, err = objectPath(out, checkpointPath); err != nil {
		return trial, err
	}
	defer func() {
		if err != nil {
			_ = Revert(ctx, r, dir, trial)
		}
	}()
	if trial.UUID, err = newUUID(); err != nil {
		return trial, errors.New("generate profile id")
	}
	if err = writeProfile(dir, c, trial.UUID); err != nil {
		return trial, err
	}
	if _, err = r.Run(ctx, "nmcli", "connection", "load", profilePath(dir, trial.UUID)); err != nil {
		return trial, errors.New("network profile refused")
	}
	if _, err = r.Run(ctx, "nmcli", "--wait", fmt.Sprint(activationSeconds-10), "connection", "up", "uuid", trial.UUID, "ifname", c.Interface); err != nil {
		return trial, errors.New("the new address did not come up")
	}
	prefix, err := newAddress(ctx, r, c)
	if err != nil {
		return trial, err
	}
	trial.Address = prefix.Addr().String()
	if _, err = call(ctx, r, "CheckpointAdjustRollbackTimeout", "ou", trial.Checkpoint, fmt.Sprint(TrialSeconds)); err != nil {
		return trial, errors.New("start the trial period")
	}
	return trial, nil
}

// newAddress reads the address back; NetworkManager may publish it a moment
// after the connection is up.
func newAddress(ctx context.Context, r Runner, c Config) (netip.Prefix, error) {
	for try := 0; ; try++ {
		out, err := r.Run(ctx, "nmcli", "--get-values", "IP4.ADDRESS", "device", "show", c.Interface)
		if err != nil {
			return netip.Prefix{}, errors.New("read the new address")
		}
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "|")
		first, _, _ = strings.Cut(first, "\n")
		prefix, err := netip.ParsePrefix(strings.TrimSpace(first))
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() && (c.Mode != ModeStatic || prefix.String() == c.Address) {
			return prefix, nil
		}
		if try == addressTries {
			return netip.Prefix{}, errors.New("no private IPv4 address after the change")
		}
		time.Sleep(addressPause)
	}
}

// UseDHCP replaces the setup by DHCP at once, without a trial. Only the
// emergency menu at the device uses it.
func UseDHCP(ctx context.Context, r Runner, dir, name string) error {
	c, err := Normalize(Config{Interface: name, Mode: ModeDHCP})
	if err != nil {
		return err
	}
	uuid, err := WriteProfile(dir, c)
	if err != nil {
		return err
	}
	// Reload also forgets the profiles whose files are gone.
	if _, err = r.Run(ctx, "nmcli", "connection", "reload"); err != nil {
		return errors.New("network profile refused")
	}
	if _, err = r.Run(ctx, "nmcli", "--wait", fmt.Sprint(activationSeconds-10), "connection", "up", "uuid", uuid, "ifname", c.Interface); err != nil {
		return errors.New("no address from a DHCP server")
	}
	return nil
}

// Confirm ends the trial: NetworkManager drops the checkpoint and keeps the
// new state. Without its checkpoint the change is already rolled back.
func Confirm(ctx context.Context, r Runner, dir string, trial Trial) error {
	if !checkpointPath.MatchString(trial.Checkpoint) {
		return errors.New("no running trial")
	}
	if _, err := call(ctx, r, "CheckpointDestroy", "o", trial.Checkpoint); err != nil {
		return errors.New("the trial is already over")
	}
	// Profiles of earlier changes would only wait for a chance to come back.
	for _, uuid := range profiles(dir) {
		if uuid != trial.UUID {
			_, _ = r.Run(ctx, "nmcli", "connection", "delete", "uuid", uuid)
		}
	}
	dropProfiles(dir, trial.UUID)
	return nil
}

// Revert ends the trial at once and restores the state before it.
func Revert(ctx context.Context, r Runner, dir string, trial Trial) error {
	if !checkpointPath.MatchString(trial.Checkpoint) {
		return errors.New("no running trial")
	}
	_, err := call(ctx, r, "CheckpointRollback", "o", trial.Checkpoint)
	if err != nil {
		return errors.New("the trial is already over")
	}
	if trial.UUID != "" {
		_ = os.Remove(profilePath(dir, trial.UUID))
	}
	return nil
}
