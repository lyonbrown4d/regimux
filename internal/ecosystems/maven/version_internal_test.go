package maven

import "testing"

// Signs checked against org.apache.maven.artifact.versioning.ComparableVersion
// from Maven 3.9.16.
func TestCompareMavenVersions(t *testing.T) {
	for _, test := range []struct {
		left, right string
		want        int
	}{
		{"1.0-1", "1.0.1", -1},
		{"1.0-12", "1.0.2", -1},
		{"1.0-2", "1.0-12", -1},
		{"1.0", "1.0-1", -1},
		{"1.0-0", "1", 0},
		{"1.0.0.RC1", "1.0.0-RC2", -1},
		{"1.0.0.RC1", "1-1", -1},
		{"1a1", "1-alpha-1", 0},
		{"1b2", "1-beta-2", 0},
		{"1m3", "1-MileStone3", 0},
		{"1-cr2", "1-RC2", 0},
		{"1-RC2", "1-SNAPSHOT", -1},
		{"1-SNAPSHOT", "1", -1},
		{"1", "1.0-FINAL", 0},
		{"1GA", "1release", 0},
		{"1-sp", "1-abc", -1},
		{"1-sp", "1", 1},
		{"6.1.0rc3", "6.1.0", -1},
		{"1-99999999999999999999998", "1-99999999999999999999999", -1},
		{"123456789012345.1H.5-beta", "12345678901234567890.1H.5-beta", -1},
		{"0000000000000000001", "1", 0},
	} {
		if got := compareMavenVersions(test.left, test.right); got != test.want {
			t.Errorf("compare(%q, %q) = %d, want %d", test.left, test.right, got, test.want)
		}
		if got := compareMavenVersions(test.right, test.left); got != -test.want {
			t.Errorf("compare(%q, %q) = %d, want %d", test.right, test.left, got, -test.want)
		}
	}
}
