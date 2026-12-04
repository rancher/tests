package images

type Image struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	SSHUser     string `json:"ssh_user,omitempty"`
	Suffix      string `json:"suffix,omitempty"`
	Description string `json:"description,omitempty"`
}

type Job struct {
	BaseImageID string
	Name        string
	ScriptsDir  string
	ScriptEnv   []string
	SSHUser     string
}

type PackerConfig struct {
	Template []byte
	Vars     map[string]string
	Env      map[string]string
}
