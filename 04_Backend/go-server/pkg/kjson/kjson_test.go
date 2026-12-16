package kjson

import "testing"

type inner struct {
	Name string `json:"name" kdef:""`
}

type sample struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind" kdef:"planned"`
	Cover  *string  `json:"cover" kdef:"null"`
	Count  int      `json:"count" kdef:"0"`
	Avg    float64  `json:"avg"`
	Tags   []string `json:"tags" kdef:"[]"`
	Inner  inner    `json:"inner"`
	Always *string  `json:"always"`
}

func TestDefaultsAreLeftOut(t *testing.T) {
	got, err := Marshal(sample{ID: "e1", Kind: "planned", Avg: 0})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"e1","avg":0.0,"inner":{},"always":null}`
	if string(got) != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestNonDefaultsAreWritten(t *testing.T) {
	c := "img"
	got, _ := Marshal(sample{ID: "e1", Kind: "gathering", Cover: &c, Count: 2, Avg: 4.5, Tags: []string{"a"}, Inner: inner{"x"}})
	want := `{"id":"e1","kind":"gathering","cover":"img","count":2,"avg":4.5,"tags":["a"],"inner":{"name":"x"},"always":null}`
	if string(got) != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestMarshalAllWritesDefaults(t *testing.T) {
	got, _ := MarshalAll(sample{ID: "e1", Kind: "planned", Tags: []string{}})
	want := `{"id":"e1","kind":"planned","cover":null,"count":0,"avg":0.0,"tags":[],"inner":{"name":""},"always":null}`
	if string(got) != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestDoublesKeepAFraction(t *testing.T) {
	for in, want := range map[float64]string{51.0: "51.0", 51.1694: "51.1694", -0.5: "-0.5", 1e7: "1E+07"} {
		got, _ := Marshal(in)
		if string(got) != want {
			t.Errorf("%v: got %s want %s", in, got, want)
		}
	}
}
