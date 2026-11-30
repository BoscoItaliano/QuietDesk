package config

import "quietdesk/account/wire"

type POWOverrides struct {
	Register   int `json:"register,omitempty"`
	Login      int `json:"login,omitempty"`
	Forgot     int `json:"forgot,omitempty"`
	DeviceCode int `json:"deviceCode,omitempty"`
}

func validPOWDifficulty(value int) bool {
	return value >= wire.MinPOWBits && value <= wire.MaxPOWBits
}

func (p POWOverrides) valid() bool {
	for _, bits := range []int{p.Register, p.Login, p.Forgot, p.DeviceCode} {
		if bits != 0 && !validPOWDifficulty(bits) {
			return false
		}
	}
	return true
}

func (s Settings) POWDifficulty(purpose wire.POWPurpose) int {
	var result int
	switch purpose {
	case wire.POWRegister:
		result = s.POWOverrides.Register
	case wire.POWLogin:
		result = s.POWOverrides.Login
	case wire.POWForgot:
		result = s.POWOverrides.Forgot
	case wire.POWDeviceCode:
		result = s.POWOverrides.DeviceCode
	}
	if result == 0 {
		return s.POWBits
	}
	return result
}
