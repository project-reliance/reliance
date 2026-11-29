package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/layercmd"
	"reliance/internal/profile"
	"reliance/internal/service"
	"reliance/internal/store"
	"reliance/internal/tabulate"
	"reliance/internal/wire"
	"reliance/internal/worker"
)

// The places of the service (stage 3, section 19.1).
const (
	serviceTrustPath = "/etc/reliance/trust.json"
	serviceStorePath = "/var/lib/reliance/store"
	installedBinDir  = "/opt/reliance/bin"
)

// serviceAccounts is where the start checks read the accounts and their
// groups. Tests give it accounts in memory.
var serviceAccounts layercmd.AccountDB = layercmd.Host{}

// effectiveUID gives the account that the service runs as. Tests give it
// other accounts, uid 0 among them.
var effectiveUID = os.Geteuid

// runService runs reliance service [--trust PATH] [--store PATH] until
// SIGINT or SIGTERM.
func runService(args []string, stdout, stderr io.Writer) int {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)
	return serveService(args, stdout, stderr, stop, nil)
}

// serveService is the service command without the signals of the process:
// it serves until stop gets a value. When ready is not nil, it is closed
// once the socket accepts.
func serveService(args []string, stdout, stderr io.Writer, stop <-chan os.Signal, ready chan<- struct{}) int {
	const command = "service"
	opts, ok := parseOptions(args, "--trust", "--store")
	if !ok {
		return usageProblem(stdout, stderr, command)
	}
	trustPath, dir := serviceTrustPath, serviceStorePath
	if p, given := opts["--trust"]; given {
		trustPath = p
	}
	if p, given := opts["--store"]; given {
		dir = p
	}
	if trustPath == "" {
		return usageProblem(stdout, stderr, command)
	}
	trust, err := layer.ReadTrust(trustPath)
	if err != nil {
		say(stderr, "reliance service: "+err.Error())
		return emit(stdout, stderr, problem("trust file invalid"), exitInput)
	}
	clean, ok := store.CleanPath(dir)
	if !ok {
		return emitProblem(stdout, stderr, command, errEmptyStorePath)
	}
	s, err := store.Open(clean)
	if err != nil {
		return emitProblem(stdout, stderr, command, err)
	}
	defer s.Close()
	id, err := layer.LayerID(s)
	if err != nil {
		say(stderr, "reliance service: "+err.Error())
		return emit(stdout, stderr, problem("store not initialized"), exitStore)
	}
	if id != trust.Store {
		say(stderr, "reliance service: the store is not the one that the trust file names")
		return emit(stdout, stderr, problem("wrong store"), exitStore)
	}
	binary, err := executableHash()
	if err != nil {
		return emitProblem(stdout, stderr, command, err)
	}
	places := []string{installedBinDir, filepath.Dir(trustPath), clean, filepath.Dir(trust.Socket)}
	faults := serviceAccountChecks(trust, effectiveUID())
	if faults = append(faults, startChecks(trust, serviceAccounts, places)...); len(faults) > 0 {
		items := make([]format.Value, len(faults))
		for i, f := range faults {
			items[i] = textValue(f)
		}
		say(stderr, "reliance service: the setup is not safe")
		return emit(stdout, stderr, format.MustRecord(
			format.Field{Key: "faults", Value: format.List(items)},
			format.Field{Key: "problem", Value: format.MustString("setup not safe")},
		), exitInput)
	}
	svc, err := service.New(service.Config{
		Store: s, TrustPath: trustPath, Binary: binary,
		Profile: profile.Default(profile.ThisGate()),
		Gate:    tabulate.Identity{Version: gateVersion, Revision: shownRevision(revision)},
		Start:   serviceWorkers, Random: rand.Reader, Now: time.Now,
	})
	if err != nil {
		return emitProblem(stdout, stderr, command, err)
	}
	l, err := wire.Listen(trust.Socket, int(trust.Group))
	if err != nil {
		say(stderr, "reliance service: "+err.Error())
		return emit(stdout, stderr, problem("socket cannot be made"), exitInput)
	}
	if ready != nil {
		close(ready)
	}
	served := make(chan error, 1)
	go func() { served <- wire.Serve(l, svc) }()
	var serveErr error
	select {
	case <-stop:
		l.Close()
		serveErr = <-served
	case serveErr = <-served:
		l.Close()
	}
	if err := os.Remove(trust.Socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		say(stderr, "reliance service: the socket cannot be removed: "+err.Error())
	}
	if serveErr != nil {
		say(stderr, "reliance service: "+serveErr.Error())
		return emit(stdout, stderr, problem("machine failure"), exitMachine)
	}
	return emit(stdout, stderr, format.MustRecord(format.Field{Key: "stopped", Value: format.Bool(true)}), exitDone)
}

// executableHash gives the SHA-256 of the running program, read once from
// /proc/self/exe, so a check record names the bytes that made it.
func executableHash() (string, error) {
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return "", fmt.Errorf("open the running program: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("read the running program: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// serviceWorkers starts the restricted workers of the service under the
// profile.
func serviceWorkers(ctx context.Context, role tabulate.Role, p *profile.Profile) (tabulate.Runner, error) {
	lim := worker.Limits{Steps: p.Steps(), ValueBytes: p.ValueBytes(), WorkerBytes: p.WorkerBytes(), CallTime: p.CallTime()}
	w, err := worker.Start(ctx, worker.Role(role), lim)
	if err != nil {
		return nil, err
	}
	return w, nil
}

// serviceAccountChecks check the account that the service runs as: it is
// the service account of the trust file, whose uid clients check before
// they send a byte, and that account is not uid 0, because the service
// runs generated code. Each fault names the uid the service runs as and
// the service uid.
func serviceAccountChecks(t *layer.Trust, euid int) []string {
	var faults []string
	if int64(euid) != int64(t.Service) {
		faults = append(faults, fmt.Sprintf("the service runs as uid %d, not as the service account %d of the trust file", euid, t.Service))
	}
	if t.Service == 0 {
		faults = append(faults, fmt.Sprintf("the trust file names uid 0 as the service account; the service runs as uid %d", euid))
	}
	return faults
}

// startChecks are the checks of section 22.1 that an account without
// rights can make: every assistant and build account is in the account
// database, is not the maintainer, the service or uid 0, and none of its
// groups other than the client group owns a place of the service or the
// home of the maintainer. A place that is not there is owned by no group.
func startChecks(t *layer.Trust, db layercmd.AccountDB, places []string) []string {
	users, err := db.Users()
	if err != nil {
		return []string{"the account database cannot be read: " + err.Error()}
	}
	groups, err := db.Groups()
	if err != nil {
		return []string{"the group database cannot be read: " + err.Error()}
	}
	byUID := map[uint32]layercmd.User{}
	for _, u := range users {
		if _, seen := byUID[u.UID]; !seen {
			byUID[u.UID] = u
		}
	}
	var maintainer uint32
	for _, a := range t.Accounts {
		if a.Role == layer.Maintainer {
			maintainer = a.UID
			if u, ok := byUID[a.UID]; ok && u.Home != "" {
				places = append(places, u.Home)
			}
		}
	}
	var faults []string
	for _, a := range t.Accounts {
		if a.Role == layer.Maintainer {
			continue
		}
		if a.UID == 0 || a.UID == t.Service || a.UID == maintainer {
			faults = append(faults, fmt.Sprintf("the account %d is uid 0, the service or the maintainer", a.UID))
			continue
		}
		u, ok := byUID[a.UID]
		if !ok {
			faults = append(faults, fmt.Sprintf("the account %d is not in the account database", a.UID))
			continue
		}
		gids := []uint32{u.GID}
		for _, g := range groups {
			for _, m := range g.Members {
				if m == u.Name {
					gids = append(gids, g.GID)
				}
			}
		}
		for _, gid := range gids {
			if gid == t.Group {
				continue
			}
			for _, p := range places {
				var st syscall.Stat_t
				if err := syscall.Lstat(p, &st); err == nil && st.Gid == gid {
					faults = append(faults, fmt.Sprintf("the group %d of the account %d owns %s", gid, a.UID, p))
				}
			}
		}
	}
	return faults
}
