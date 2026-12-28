package crashlab

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// postgres is a throwaway database that we can crash.
type postgres struct {
	bin, data, port string

	mu   sync.Mutex // held while it's down
	down bool       // it crashed and couldn't start again
}

func startPostgres(dir string) (*postgres, error) {
	out, err := exec.Command("pg_config", "--bindir").Output()
	if err != nil {
		return nil, fmt.Errorf("PostgreSQL must be installed (pg_config not found): %w", err)
	}
	addr, err := freeAddr()
	if err != nil {
		return nil, err
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	pg := &postgres{bin: strings.TrimSpace(string(out)), data: filepath.Join(dir, "pg"), port: port}
	if os.Getuid() == 0 { // PostgreSQL refuses to run as root
		if err := exec.Command("chown", "postgres", dir).Run(); err != nil {
			return nil, err
		}
	}
	if err := pg.run("initdb", "-D", pg.data, "-U", "postgres", "--auth=trust"); err != nil {
		return nil, err
	}
	return pg, pg.ctl("start")
}

func (pg *postgres) url(database string) string {
	return "postgres://postgres@127.0.0.1:" + pg.port + "/" + database
}

// claim makes sure only one crash happens at a time. If it returns true, crash
// must follow.
func (pg *postgres) claim() bool { return pg.mu.TryLock() }

func (pg *postgres) crash(wait func()) error {
	defer pg.mu.Unlock() // locked by claim
	pg.down = true
	if err := pg.ctl("stop", "-m", "immediate"); err != nil {
		return err
	}
	wait()
	if err := pg.ctl("start"); err != nil {
		return err
	}
	pg.down = false
	return nil
}

func (pg *postgres) up() bool {
	if !pg.mu.TryLock() {
		return false
	}
	defer pg.mu.Unlock()
	return !pg.down
}

func (pg *postgres) stop() {
	pg.mu.Lock() // let a crash finish first
	defer pg.mu.Unlock()
	_ = pg.ctl("stop", "-m", "immediate")
}

func (pg *postgres) ctl(args ...string) error {
	// The small WAL keeps a database that runs for weeks from filling the disk.
	return pg.run("pg_ctl", append([]string{"-D", pg.data, "-w", "-l", pg.data + ".log",
		"-o", "-p " + pg.port + " -c listen_addresses=127.0.0.1 -c unix_socket_directories='' -c max_wal_size=64MB -c min_wal_size=32MB"}, args...)...)
}

func (pg *postgres) run(name string, args ...string) error {
	args = append([]string{filepath.Join(pg.bin, name)}, args...)
	if os.Getuid() == 0 {
		args = append([]string{"runuser", "-u", "postgres", "--"}, args...)
	}
	c := exec.Command(args[0], args[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Ctrl+C shouldn't reach the database
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
