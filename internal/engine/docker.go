package engine

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Floci runs RDS and ElastiCache as sibling containers on Docker's bridge network. Lambdas
// share that network but the host may not route to it (Kiri doesn't), and Floci reports
// ElastiCache as localhost. These helpers use the active docker context, whatever the
// runtime (Kiri, OrbStack, Docker Desktop, Colima).

// containerIP returns the bridge IP of a named container, waiting up to 30s for it to start.
func containerIP(name string) (string, error) {
	var last error
	for range 30 {
		out, err := exec.Command("docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", name).Output()
		if ip := strings.Fields(string(out)); err == nil && len(ip) > 0 {
			return ip[0], nil
		}
		last = err
		time.Sleep(time.Second)
	}
	return "", fmt.Errorf("container %s has no IP: %v", name, last)
}

// sqlContainer finds the Floci RDS container serving database dbName.
// ponytail: matched by database name since Floci names RDS containers by a hash; two
// local apps with the same database name are ambiguous and fail loudly.
func sqlContainer(engine, dbName string) (string, error) {
	out, err := exec.Command("docker", "ps", "-q", "--filter", "name=floci-aws-rds-").Output()
	if err != nil {
		return "", err
	}
	key := "POSTGRES_DB=" + dbName
	if engine == "mysql" {
		key = "MYSQL_DATABASE=" + dbName
	}
	var matches []string
	for _, id := range strings.Fields(string(out)) {
		env, _ := exec.Command("docker", "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", id).Output()
		if bytes.Contains(env, []byte(key+"\n")) {
			matches = append(matches, id)
		}
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("found %d Floci %s containers for database %q, want 1", len(matches), engine, dbName)
	}
	return matches[0], nil
}

// execSQL pipes script into the database's own CLI inside its container.
// querySQL runs query and returns its rows, unaligned without headers.
func querySQL(engine, dbName, query string) (string, error) {
	id, err := sqlContainer(engine, dbName)
	if err != nil {
		return "", err
	}
	args := []string{"exec", id, "psql", "-U", sqlUser, "-d", dbName, "-tA", "-c", query}
	if engine == "mysql" {
		args = []string{"exec", id, "mysql", "-u" + sqlUser, "-p" + sqlPassword, "-N", "-B", "-e", query, dbName}
	}
	var stderr strings.Builder
	cmd := exec.Command("docker", args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func execSQL(engine, dbName, script string) error {
	id, err := sqlContainer(engine, dbName)
	if err != nil {
		return err
	}
	args := []string{"exec", "-i", id, "psql", "-U", sqlUser, "-d", dbName, "-v", "ON_ERROR_STOP=1", "-q"}
	if engine == "mysql" {
		args = []string{"exec", "-i", id, "mysql", "-u" + sqlUser, "-p" + sqlPassword, dbName}
	}
	cmd := exec.Command("docker", args...)
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
