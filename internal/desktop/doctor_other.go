//go:build !linux

package desktop

func linuxDoctorChecks() []DoctorCheck { return nil }
