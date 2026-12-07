package packer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/rancher/shepherd/extensions/cloudcredentials"
	"github.com/rancher/tests/actions/images"
	"github.com/rancher/tests/actions/provisioning"
	"github.com/sirupsen/logrus"
)

var (
	osReleaseMarker = regexp.MustCompile(`IMAGE_OS_RELEASE=([^\r\n]+)`)
	initOnce        sync.Once
	initErr         error
	printMu         sync.Mutex
)

type prefixWriter struct {
	prefix string
	out    io.Writer
	buf    []byte
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		printMu.Lock()
		io.WriteString(w.out, w.prefix+string(w.buf[:i+1]))
		printMu.Unlock()
		w.buf = w.buf[i+1:]
	}
}

// Build writes the provider's template to a temp dir, runs packer, and returns packer's artifact ID
// for the new image and the OS release reported by the build VM after the update (e.g. "Ubuntu 26.04").
// All variables travel through PKR_VAR_* environment variables so secrets never reach the
// command line or the template on disk. Unless verbose, packer's output is only printed if the build fails.
// With cleanup false, a failed build's VM is left running instead of being terminated.
func Build(ctx context.Context, p provisioning.Provider, credential cloudcredentials.CloudCredential, job images.Job, verbose, cleanup bool) (artifact, osRelease string, err error) {
	if _, err := exec.LookPath("packer"); err != nil {
		return "", "", fmt.Errorf("packer not found in PATH: %w", err)
	}

	cfg, err := p.ImagePackerConfigFunc(credential, job)
	if err != nil {
		return "", "", err
	}

	dir, err := os.MkdirTemp("", "imageupdater-*")
	if err != nil {
		return "", "", err
	}

	defer os.RemoveAll(dir)

	if err := os.WriteFile(filepath.Join(dir, "build.pkr.hcl"), cfg.Template, 0o600); err != nil {
		return "", "", err
	}

	env := os.Environ()
	for k, v := range cfg.Vars {
		env = append(env, "PKR_VAR_"+k+"="+v)
	}

	for k, v := range cfg.Env {
		env = append(env, k+"="+v)
	}

	var output bytes.Buffer
	var stdout, stderr io.Writer = &output, &output
	if verbose {
		prefix := "[" + job.BaseImageID + "] "
		stdout = io.MultiWriter(&prefixWriter{prefix: prefix, out: os.Stdout}, &output)
		stderr = &prefixWriter{prefix: prefix, out: os.Stderr}
	}

	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "packer", args...)
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, stdout, stderr
		if err := cmd.Run(); err != nil {
			if !verbose {
				printMu.Lock()
				fmt.Fprintf(os.Stderr, "--- packer output for %s ---\n%s", job.BaseImageID, output.String())
				printMu.Unlock()
			}
			return fmt.Errorf("packer %s for %s: %w", args[0], job.BaseImageID, err)
		}
		return nil
	}

	initOnce.Do(func() { initErr = run("init", ".") })
	if initErr != nil {
		return "", "", initErr
	}

	onError := "-on-error=cleanup"
	if !cleanup {
		onError = "-on-error=abort"
	}

	if err := run("build", "-color=false", onError, "."); err != nil {
		if !cleanup {
			logrus.Warnf("cleanup is disabled, the build instance for %s was left running (Name tag %q) and must be deleted manually", job.BaseImageID, job.Name)
		}
		return "", "", err
	}

	m := osReleaseMarker.FindAllStringSubmatch(output.String(), -1)
	if len(m) == 0 {
		return "", "", fmt.Errorf("packer output has no IMAGE_OS_RELEASE line from detect-os.sh")
	}
	osRelease = strings.TrimSpace(m[len(m)-1][1])

	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", "", fmt.Errorf("reading packer manifest: %w", err)
	}

	var manifest struct {
		Builds []struct {
			ArtifactID string `json:"artifact_id"`
		} `json:"builds"`
	}

	if err := json.Unmarshal(raw, &manifest); err != nil || len(manifest.Builds) == 0 {
		return "", "", fmt.Errorf("packer manifest has no build: %v", err)
	}

	return manifest.Builds[len(manifest.Builds)-1].ArtifactID, osRelease, nil
}
