package updates

import "testing"

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b    string
		want    int
		wantErr bool
	}{
		{"0.1.0", "0.1.0-rc.2", 1, false},
		{"0.1.0-rc.2", "0.1.0", -1, false},
		{"0.1.0-rc.2", "0.1.0-rc.10", -1, false},
		{"v1.2.3", "1.2.3", 0, false},
		{"1.10.0", "1.9.9", 1, false},
		{"1.0.0+build5", "1.0.0", 0, false},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1, false},
		{"1.0.0-1", "1.0.0-alpha", -1, false},
		{"abc", "1.0.0", 0, true},
		{"1.0.0", "1.0", 0, true},
		{"1.0.0", "", 0, true},
	}
	for _, tt := range tests {
		got, err := Compare(tt.a, tt.b)
		if (err != nil) != tt.wantErr {
			t.Errorf("Compare(%q,%q) err = %v, wantErr %v", tt.a, tt.b, err, tt.wantErr)
			continue
		}
		if got != tt.want {
			t.Errorf("Compare(%q,%q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
