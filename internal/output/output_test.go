package output

import (
	"strings"
	"testing"
)

func TestTable(t *testing.T) {
	table := Table{Header: []string{"NAME", "N"}}
	table.Add("椅子", "1")
	table.Add("a\x1b[31m\tb", "2")

	var tty, plain strings.Builder
	if err := table.Write(&tty, true, false); err != nil {
		t.Fatal(err)
	}
	if want := "NAME      N\n椅子      1\na [31m b  2\n"; tty.String() != want {
		t.Errorf("tty:\n%q\nwant\n%q", tty.String(), want)
	}
	if err := table.Write(&plain, false, true); err != nil {
		t.Fatal(err)
	}
	if want := "椅子\t1\na [31m b\t2\n"; plain.String() != want {
		t.Errorf("plain = %q", plain.String())
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("椅子椅子", 5); got != "椅子…" {
		t.Errorf("got %q", got)
	}
}

func TestSelect(t *testing.T) {
	items := []map[string]any{{"a": 1, "b": 2}, {"b": 3}}
	got, err := Select(items, []string{"a"})
	if err != nil || len(got[0]) != 1 || got[1]["a"] != nil {
		t.Errorf("got %v, %v", got, err)
	}
	if _, err := Select(items, []string{"c"}); err == nil || !strings.Contains(err.Error(), "a, b") {
		t.Errorf("err = %v", err)
	}
	if got, err := Select(nil, []string{"c"}); err != nil || got == nil {
		t.Errorf("empty input: %v, %v", got, err)
	}
}

func TestJSON(t *testing.T) {
	items := []map[string]any{{"uid": "x", "n": 1}, {"uid": "y<", "n": 2}}
	for jq, want := range map[string]string{
		"":                `[{"n":1,"uid":"x"},{"n":2,"uid":"y<"}]` + "\n",
		".[].uid":         "x\ny<\n",
		"map(.n) | add":   "3\n",
		".[] | {uid}":     `{"uid":"x"}` + "\n" + `{"uid":"y<"}` + "\n",
		".[] | .missing?": "null\nnull\n",
	} {
		var b strings.Builder
		if err := JSON(&b, items, jq, false); err != nil || b.String() != want {
			t.Errorf("%q: got %q, %v", jq, b.String(), err)
		}
	}
	for _, jq := range []string{".[", ".[].uid.x", "nofunc"} {
		if err := JSON(&strings.Builder{}, items, jq, false); err == nil {
			t.Errorf("%q succeeded", jq)
		}
	}
}
