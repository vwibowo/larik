package config

import "fmt"

// EffectiveMode keeps zero-value configurations compatible with Build mode.
func (c Config) EffectiveMode() string {
	if c.Mode == "" {
		return "build"
	}
	return c.Mode
}

func ValidateMode(mode string) error {
	switch mode {
	case "", "build", "plan":
		return nil
	default:
		return fmt.Errorf("mode must be plan or build, got %q", mode)
	}
}
