package web

import "testing"

func TestOverviewOnlineRate(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		devices, online, percent, offline int
	}{
		{"empty", 0, 0, 0, 0},
		{"all offline", 7, 0, 0, 7},
		{"round down", 3, 1, 33, 2},
		{"round up", 3, 2, 67, 1},
		{"round half up", 8, 1, 13, 7},
		{"all online", 9, 9, 100, 0},
		{"above total", 5, 7, 100, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := overview{Devices: tc.devices, Online: tc.online}
			if got := o.OnlineRate(); got != tc.percent {
				t.Errorf("OnlineRate() = %d, want %d", got, tc.percent)
			}
			if got := o.Offline(); got != tc.offline {
				t.Errorf("Offline() = %d, want %d", got, tc.offline)
			}
		})
	}
}

func TestMeterLevel(t *testing.T) {
	for _, tc := range []struct {
		used, limit int
		want        string
	}{
		{0, 250, ""},
		{136, 250, ""},
		{199, 250, ""},
		{200, 250, "warn"},
		{855, 1000, "warn"},
		{249, 250, "warn"},
		{250, 250, "danger"},
		{260, 250, "danger"},
	} {
		if got := meterLevel(tc.used, tc.limit); got != tc.want {
			t.Errorf("meterLevel(%d, %d) = %q, want %q", tc.used, tc.limit, got, tc.want)
		}
	}
}

func TestOverviewRelayAmount(t *testing.T) {
	for _, used := range []int64{0, 123456789} {
		got := (overview{RelayUsed: used}).RelayAmount()
		if got.Bytes != used || !got.Reported {
			t.Errorf("RelayAmount() = %+v, want %d reported bytes", got, used)
		}
	}
}
