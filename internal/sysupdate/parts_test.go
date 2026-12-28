package sysupdate

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

type memoryFile struct {
	bytes.Buffer
}

func (*memoryFile) Close() error { return nil }

func TestPartsAreExactlyTheListedOnes(t *testing.T) {
	release := Release{Version: 7, Name: "1.2.3"}
	split := func(data string, size int64) (PartList, map[string]*memoryFile, error) {
		files := map[string]*memoryFile{}
		l, err := Split(strings.NewReader(data), release, size, func(name string) (io.WriteCloser, error) {
			files[name] = &memoryFile{}
			return files[name], nil
		})
		return l, files, err
	}
	for data, want := range map[string]int{"a": 1, "abc": 1, "abcd": 2, "abcdef": 2, "abcdefg": 3} {
		l, files, err := split(data, 3)
		if err != nil || len(l.Parts) != want || len(files) != want {
			t.Fatal(data, l, err)
		}
		encoded, err := l.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if l, err = ParsePartList(encoded); err != nil {
			t.Fatal(data, err)
		}
		var joined bytes.Buffer
		for _, p := range l.Parts {
			if err = p.Check(&joined, files[p.Name]); err != nil {
				t.Fatal(data, p, err)
			}
		}
		if joined.String() != data {
			t.Fatal("joined", joined.String())
		}
	}
	if _, _, err := split("", 3); err == nil {
		t.Fatal("empty package")
	}
	if _, _, err := split(strings.Repeat("a", maxParts+1), 1); err == nil {
		t.Fatal("too many parts")
	}
	l, _, err := split("abcdef", 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"abd", "ab", "abcd", ""} {
		if l.Parts[0].Check(io.Discard, strings.NewReader(other)) == nil {
			t.Fatal("accepted", other)
		}
	}
	good, _ := l.Encode()
	for old, now := range map[string]string{
		`.ubos.02"`:       `.ubos.03"`,
		`"format": 1`:     `"format": 2`,
		`"bytes": 6`:      `"bytes": 7`,
		`"version": 7`:    `"version": 0`,
		`"name": "1.2.3"`: `"name": "../x"`,
		`"parts"`:         `"other": 1, "parts"`,
	} {
		changed := strings.Replace(string(good), old, now, 1)
		if changed == string(good) {
			t.Fatal("nothing changed", old)
		}
		if _, err := ParsePartList([]byte(changed)); err == nil {
			t.Fatal("accepted", now)
		}
	}
}
