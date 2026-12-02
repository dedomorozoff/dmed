package run

import "testing"

func TestParseLocations(t *testing.T) {
	cases := []struct {
		name string
		line string
		want []Location // Path, Line, Col only; Start/End checked separately
	}{
		{
			name: "go compiler",
			line: "main.go:12:5: undefined: x",
			want: []Location{{Path: "main.go", Line: 12, Col: 5}},
		},
		{
			name: "relative path, line only",
			line: "./internal/x/y.go:3: missing return",
			want: []Location{{Path: "./internal/x/y.go", Line: 3}},
		},
		{
			name: "absolute path",
			line: "/home/u/x.go:3:1: boom",
			want: []Location{{Path: "/home/u/x.go", Line: 3, Col: 1}},
		},
		{
			name: "windows drive keeps its colon",
			line: `C:\src\main.go:12:5: boom`,
			want: []Location{{Path: `C:\src\main.go`, Line: 12, Col: 5}},
		},
		{
			name: "quoted path with spaces",
			line: `"my file.go:7:2": boom`,
			want: []Location{{Path: "my file.go", Line: 7, Col: 2}},
		},
		{
			name: "two locations on one line",
			line: "a.go:1:2 and b.go:3:4",
			want: []Location{
				{Path: "a.go", Line: 1, Col: 2},
				{Path: "b.go", Line: 3, Col: 4},
			},
		},
		{
			name: "trailing colon after the column",
			line: "x_test.go:10:2: failed",
			want: []Location{{Path: "x_test.go", Line: 10, Col: 2}},
		},
		{
			name: "no location in a test summary",
			line: "ok  \tdmed/internal/run\t0.123s",
		},
		{
			name: "a URL is not a file",
			line: "see http://example.com:8080/x for details",
		},
		{
			name: "a clock is not a file",
			line: "finished at 12:30:00",
		},
		{
			name: "a bare identifier is not a file",
			line: "error:12: something",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseLocations(tc.line)
			if len(got) != len(tc.want) {
				t.Fatalf("ParseLocations(%q) = %+v, want %d", tc.line, got, len(tc.want))
			}
			for i := range tc.want {
				if got[i].Path != tc.want[i].Path || got[i].Line != tc.want[i].Line || got[i].Col != tc.want[i].Col {
					t.Errorf("loc %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestParseLocationOffsetsCoverTheToken(t *testing.T) {
	line := "main.go:12:5: undefined: x"
	got := ParseLocations(line)
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	if span := line[got[0].Start:got[0].End]; span != "main.go:12:5" {
		t.Fatalf("span = %q, want main.go:12:5", span)
	}

	quoted := `"my file.go:7:2": boom`
	got = ParseLocations(quoted)
	if len(got) != 1 {
		t.Fatalf("quoted got %+v", got)
	}
	if span := quoted[got[0].Start:got[0].End]; span != "my file.go:7:2" {
		t.Fatalf("quoted span = %q", span)
	}
}
