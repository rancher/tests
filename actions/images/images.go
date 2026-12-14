package images

type Image struct {
	ID           string `json:"id"`
	Name         string `json:"name,omitempty"`
	SSHUser      string `json:"ssh_user,omitempty"`
	Suffix       string `json:"suffix,omitempty"`
	Description  string `json:"description,omitempty"`
	Immutable    bool   `json:"immutable,omitempty"`
	InstanceType string `json:"instance_type,omitempty"`
	SELinux      string `json:"-"`
}

type Job struct {
	BaseImageID       string
	Name              string
	ScriptsDir        string
	ScriptEnv         []string
	SSHUser           string
	SSHKeyName        string
	SSHPrivateKeyFile string
	RunID             string
	SudoPassword      string
	InstanceType      string
	ImmutableSteps    int
}

type PackerConfig struct {
	Template []byte
	Vars     map[string]string
	Env      map[string]string
}
