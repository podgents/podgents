package config

// Metrics configures machine-local Categraf collectors and an optional external Remote Write destination.
type Metrics struct {
	ManagedWorkspace string `yaml:"managed_workspace,omitempty"`
	CategrafDir      string `yaml:"categraf_dir,omitempty"`
	WriteURL         string `yaml:"write_url,omitempty"`
	TokenFile        string `yaml:"token_file,omitempty"`
}
