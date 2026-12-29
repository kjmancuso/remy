package importer

import "testing"

func TestISODuration(t *testing.T) {
	for in, want := range map[string]string{
		"15 min": "PT15M", "1 hr 30 min": "PT1H30M", "2 hours": "PT2H", "1h30m": "PT1H30M", "1 hour and 5 minutes": "PT1H5M", "90 Mins.": "PT90M",
		"": "", "0 min": "", "overnight": "", "10-15 min": "", "1 1/2 hours": "", "45": "", "2 days": "", "about 2 hr": "",
	} {
		if got := isoDuration(in); got != want {
			t.Errorf("%q gave %q, want %q", in, got, want)
		}
	}
}
