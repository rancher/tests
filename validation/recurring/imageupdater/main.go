package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rancher/shepherd/extensions/cloudcredentials"
	"github.com/rancher/shepherd/pkg/config"
	"github.com/rancher/tests/actions/images"
	"github.com/rancher/tests/actions/provisioning"
	"github.com/rancher/tests/validation/recurring/imageupdater/packer"
	"github.com/sirupsen/logrus"
	"sigs.k8s.io/yaml"
)

var scriptEnv = []struct {
	name     string
	required bool
}{
	{"IMAGE_USERNAME", true},
	{"IMAGE_PASSWORD", true},
	{"IMAGE_SSH_PUBLIC_KEY", true},
	{"IMAGE_RHSM_ORG", false},
	{"IMAGE_RHSM_ACTIVATION_KEY", false},
	{"IMAGE_SLES_REGISTRATION_CODE", false},
	{"IMAGE_SLES_EMAIL", false},
}

type options struct {
	providerName, configPath, baseImages, scriptsDir string
	namePrefix, nameSuffix, description              string
	verbose                                          bool
	parallel                                         int
}

type updater struct {
	options
	provider   provisioning.Provider
	credential cloudcredentials.CloudCredential
	env        []string
	random     string
}

type result struct {
	label  string
	osName string
	row    string
	err    error
}

func main() {
	var o options
	flag.StringVar(&o.providerName, "provider", "aws", "cloud provider (aws)")
	flag.StringVar(&o.configPath, "config", os.Getenv("CATTLE_TEST_CONFIG"), "cattle config file holding the provider credentials, e.g. awsCredentials (defaults to $CATTLE_TEST_CONFIG)")
	flag.StringVar(&o.baseImages, "base-images", "", `required: YAML or JSON list of the images to update, e.g. [{"id":"ami-0123","ssh_user":"ubuntu"}]`)
	flag.StringVar(&o.scriptsDir, "scripts-dir", "actions/os", "directory containing the OS setup scripts and detect-os.sh")
	flag.StringVar(&o.namePrefix, "name-prefix", "[Hostbusters]", "prefix of new image names: '<prefix> <OS> <version> [<suffix>] - <3 random characters>'")
	flag.StringVar(&o.nameSuffix, "name-suffix", "", "default suffix added to new image names before the random characters, for images without their own suffix: '<prefix> <OS> <version> <suffix> - <3 random characters>'")
	flag.StringVar(&o.description, "description", "", "default description of new images, for images without their own description")
	flag.BoolVar(&o.verbose, "verbose", false, "stream packer's output live (by default it is only printed, in full, if a build fails)")
	flag.IntVar(&o.parallel, "parallel", 1, "number of images to build at the same time, 1 to 5 (limited by your AWS vCPU quota and snapshot copy limits)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx, o); err != nil {
		logrus.Fatal(err)
	}
}

func run(ctx context.Context, o options) error {
	u, err := newUpdater(o)
	if err != nil {
		return err
	}

	targets, labels, err := u.discovery()
	if err != nil {
		return err
	}

	results := u.updateAllImages(ctx, targets, labels)

	return u.report(ctx, results)
}

// newUpdater validates the flags and loads the provider, its credentials and the setup script inputs.
func newUpdater(o options) (*updater, error) {
	u := &updater{options: o}

	if strings.TrimSpace(o.baseImages) == "" {
		return nil, fmt.Errorf("--base-images is required")
	}

	if strings.TrimSpace(o.namePrefix) == "" {
		return nil, fmt.Errorf("--name-prefix must not be empty")
	}

	if o.parallel < 1 || o.parallel > 5 {
		return nil, fmt.Errorf("--parallel must be between 1 and 5, got %d", o.parallel)
	}

	scriptsDir, err := filepath.Abs(o.scriptsDir)
	if err != nil {
		return nil, err
	}

	u.scriptsDir = scriptsDir
	if _, err := os.Stat(filepath.Join(scriptsDir, "detect-os.sh")); err != nil {
		return nil, fmt.Errorf("--scripts-dir: %w", err)
	}

	var missing []string
	for _, v := range scriptEnv {
		value := os.Getenv(v.name)
		switch {
		case value == "" && v.required:
			missing = append(missing, v.name)
		case strings.ContainsAny(value, "'\n\r"):
			return nil, fmt.Errorf("%s must not contain single quotes or newlines", v.name)
		case value != "":
			u.env = append(u.env, v.name+"="+value)
		}
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	u.provider = provisioning.CreateProvider(o.providerName)
	if u.provider.ImagePackerConfigFunc == nil {
		return nil, fmt.Errorf("provider %q does not support image updates", o.providerName)
	}

	u.credential, err = u.provider.LoadCredentialConfigFunc(config.LoadConfigFromFile(o.configPath))
	if err != nil {
		return nil, err
	}

	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	random := make([]byte, 3)
	for i := range random {
		random[i] = alphabet[rand.IntN(len(alphabet))]
	}
	u.random = string(random)

	return u, nil
}

// discovery returns the images in --base-images, which need an ID and an SSH user, with the suffix and
// description defaults applied, and the label each one has in the summary if it fails.
func (u *updater) discovery() (targets []images.Image, labels []string, err error) {
	if err := yaml.Unmarshal([]byte(u.baseImages), &targets); err != nil {
		return nil, nil, fmt.Errorf(`--base-images must be a YAML or JSON list like [{"id":"ami-0123","ssh_user":"ubuntu"}]: %w`, err)
	}
	if len(targets) == 0 {
		return nil, nil, fmt.Errorf("--base-images has no images")
	}

	labels = make([]string, len(targets))
	for i := range targets {
		labels[i] = targets[i].ID
		if desc, _, _ := strings.Cut(targets[i].Description, " - "); desc != "" {
			labels[i] = desc
		} else if targets[i].Name != "" {
			labels[i] = targets[i].Name
		}
		if targets[i].ID == "" {
			return nil, nil, fmt.Errorf(`--base-images entry %d has no "id"`, i)
		}
		if targets[i].Name == "" {
			targets[i].Name = targets[i].ID
		}
		if targets[i].SSHUser == "" {
			return nil, nil, fmt.Errorf(`--base-images entry %d (%s) has no "ssh_user"`, i, targets[i].ID)
		}
		if targets[i].Suffix == "" {
			targets[i].Suffix = strings.TrimSpace(u.nameSuffix)
		}
		if targets[i].Description == "" {
			targets[i].Description = strings.TrimSpace(u.description)
		}
	}
	return targets, labels, nil
}

// updateAllImages builds up to --parallel images at a time. The results keep the order of the targets.
func (u *updater) updateAllImages(ctx context.Context, targets []images.Image, labels []string) []result {
	results := make([]result, len(targets))
	var wg sync.WaitGroup
	slots := make(chan struct{}, u.parallel)
	for i, t := range targets {
		if ctx.Err() != nil {
			break
		}

		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			r := &results[i]
			r.label = labels[i]
			if r.row, r.osName, r.err = u.updateImage(ctx, t); r.err != nil {
				logrus.Errorf("FAILED %s (%s): %v", r.label, t.ID, r.err)
			}
		}()
	}
	wg.Wait()

	return results
}

// updateImage builds one image and returns its row for the GitHub step summary and its OS name, e.g. "RHEL 9.8 arm64".
func (u *updater) updateImage(ctx context.Context, base images.Image) (row, osName string, err error) {
	job := images.Job{
		BaseImageID: base.ID,
		Name:        fmt.Sprintf("%s building %s %d", u.namePrefix, base.ID, time.Now().Unix()),
		ScriptsDir:  u.scriptsDir,
		ScriptEnv:   u.env,
		SSHUser:     base.SSHUser,
	}
	logrus.Infof("updating %s (%q)", base.ID, base.Name)
	artifact, osRelease, err := packer.Build(ctx, u.provider, u.credential, job, u.verbose)
	if err != nil {
		return "", "", err
	}

	name := u.namePrefix + " " + osRelease
	if base.Suffix != "" {
		name += " " + base.Suffix
	}
	name += " - " + u.random

	id, err := u.provider.RenameImageFunc(u.credential, artifact, name, base.Description)
	if err != nil {
		return "", "", fmt.Errorf("image %s was built as %q but renaming to %q failed: %w", artifact, job.Name, name, err)
	}
	logrus.Infof("created image %s (%s)", id, name)
	row = fmt.Sprintf("| %s | %s | %s | %s |\n", id, name, osRelease, base.ID)

	return row, strings.TrimSpace(osRelease + " " + base.Suffix), nil
}

// report prints a quick list of what succeeded and failed, and adds it to the GitHub run's summary page along with
// a table of the created images. It returns an error if the run was interrupted or any image failed.
func (u *updater) report(ctx context.Context, results []result) error {
	var created, succeeded, failed []string
	for _, r := range results {
		switch {
		case r.err != nil:
			failed = append(failed, r.label)
		case r.row != "":
			created = append(created, r.row)
			succeeded = append(succeeded, r.osName)
		}
	}

	lists := func(heading string) string {
		var b strings.Builder
		for _, section := range []struct {
			title string
			names []string
		}{{"Succeeded", succeeded}, {"Failed", failed}} {
			fmt.Fprintf(&b, "%s%s (%d):\n", heading, section.title, len(section.names))
			for _, name := range section.names {
				fmt.Fprintf(&b, "- %s\n", name)
			}
			b.WriteString("\n")
		}

		return b.String()
	}
	fmt.Fprint(os.Stdout, "\n"+lists(""))

	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			logrus.Warnf("could not write the step summary: %v", err)
		} else {
			defer f.Close()
			fmt.Fprintf(f, "## Summary\n\n%s", lists("### "))
			if len(created) > 0 {
				fmt.Fprintf(f, "## Created images\n\n| AMI | Name | OS | Base AMI |\n|---|---|---|---|\n%s", strings.Join(created, ""))
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("interrupted after %d of %d images: %w", len(created), len(results), err)
	}

	if len(failed) > 0 {
		return fmt.Errorf("%d of %d updates failed", len(failed), len(results))
	}

	return nil
}
