package config

// InstallationJSON uses factory settings for setup and saved settings for reinstallation.
func InstallationJSON(path string, installed bool) ([]byte, error) {
	if !installed {
		return Default().JSON()
	}
	current, err := readConfig(path, true)
	if err != nil {
		return nil, err
	}
	return current.JSON()
}
