package sandbox

// Summary is a copy of the constructed shell policy, not saved configuration.
// It contains paths/names only, never environment values.
type Summary struct {
	Mode, Network, Environment               string
	Write, DenyRead, AllowRead, AllowSockets []string
}

func (c *Confinement) Summary() Summary {
	s := Summary{Mode: "off", Environment: "inherit"}
	if c == nil {
		return s
	}
	if c.Sandboxed() {
		s.Mode, s.Network = "project", c.s.Network
		if s.Network == "" {
			s.Network = "all"
		}
	}
	if c.Filtered() {
		s.Environment = c.e.Mode
	}
	s.Write = append([]string(nil), c.s.Write...)
	s.DenyRead = append([]string(nil), c.s.DenyRead...)
	s.AllowRead = append([]string(nil), c.s.AllowRead...)
	s.AllowSockets = append([]string(nil), c.s.AllowSockets...)
	return s
}
