package api

import "testing"

func TestParseMemory(t *testing.T) {
	cases := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"1048576", 1 << 20, false},
		{"64Ki", 64 << 10, false},
		{"128Mi", 128 << 20, false},
		{"1Gi", 1 << 30, false},
		{"0", 0, false},
		{"", 0, true},
		{"12Q", 0, true},
		{"-5Mi", 0, true},
		{"Mi", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseMemory(tc.in)
		if tc.wantErr != (err != nil) {
			t.Errorf("ParseMemory(%q): err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseMemory(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseCPU(t *testing.T) {
	cases := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"500m", 500, false},
		{"1", 1000, false},
		{"2", 2000, false},
		{"0", 0, false},
		{"", 0, true},
		{"m", 0, true},
		{"-100m", 0, true},
		{"1.5", 0, true}, // decimals not supported; use millicores
	}
	for _, tc := range cases {
		got, err := ParseCPU(tc.in)
		if tc.wantErr != (err != nil) {
			t.Errorf("ParseCPU(%q): err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseCPU(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
