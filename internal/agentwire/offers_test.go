package agentwire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestOffersRequireLocalProfileBindingAndLiveDeadline(t *testing.T) {
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	binding := Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
	valid := Offer{ProtocolVersion: 1, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: now.Add(time.Minute)}
	decode := func(offers []Offer) error {
		data, _ := json.Marshal(offers)
		_, e := DecodeOffers(data, binding, now)
		return e
	}
	if e := decode([]Offer{valid}); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*Offer){
		func(o *Offer) { o.ProtocolVersion = 2 }, func(o *Offer) { o.SourceID = "foreign" }, func(o *Offer) { o.RepositoryID = "foreign" }, func(o *Offer) { o.PolicyID = "unregistered" }, func(o *Offer) { o.Operation = "shell" }, func(o *Offer) { o.ExecutionID = "../" }, func(o *Offer) { o.JobID = "../job" }, func(o *Offer) { o.LeaseUntil = now }, func(o *Offer) { o.LeaseUntil = now.Add(11 * time.Minute) },
	} {
		bad := valid
		bad.JobID = "other-job"
		bad.ExecutionID = strings.Repeat("b", 32)
		change(&bad)
		if decode([]Offer{valid, bad}) == nil {
			t.Fatal("unsafe offer response accepted")
		}
	}
	encoded, _ := json.Marshal([]Offer{valid})
	for _, field := range []string{`"command":"untrusted"`, `"protocol_version":1`, `"ProtocolVersion":1`} {
		altered := append(append([]byte(nil), encoded[:len(encoded)-2]...), []byte(","+field+"}]")...)
		if _, e := DecodeOffers(altered, binding, now); e == nil {
			t.Fatal("unknown or ambiguous field accepted on otherwise valid offer")
		}
	}
	if decode([]Offer{valid, valid}) == nil {
		t.Fatal("duplicate execution accepted")
	}
	for _, input := range []string{"null", "{}", strings.Repeat(" ", MaxOffersBytes+1), `[{"protocol_version":1,"protocol_version":1}]`, `[{"command":"untrusted"}]`} {
		if _, e := DecodeOffers([]byte(input), binding, now); e == nil {
			t.Fatal("invalid response accepted")
		}
	}
	if offers, e := DecodeOffers([]byte("[]"), binding, now); e != nil || len(offers) != 0 {
		t.Fatal("empty work list rejected")
	}
}
