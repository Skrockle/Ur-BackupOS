package rustfsiam

import (
	"encoding/json"

	"ur-backupos/internal/objectrepo"
)

// SourcePolicy is the qualified append-only policy of one source
// (docs/development/2026-11-15-s3-persource-iam-qualification.md): read,
// write and list on the source's bucket and prefix, delete and multipart
// abort only below <prefix>/locks/ so restic can release its own locks. The
// bucket location and object-lock configuration stay readable: restic reads
// the region and the adapter verifies the lock contract fail-closed before
// each run. Without a prefix the source owns the whole bucket; locks are then
// removable at its root and in the repositories the console creates there.
func SourcePolicy(bucket, prefix string) []byte {
	objects := "arn:aws:s3:::" + bucket + "/*"
	locks := []string{"arn:aws:s3:::" + bucket + "/locks/*"}
	for _, created := range objectrepo.CreatedPrefixes() {
		locks = append(locks, "arn:aws:s3:::"+bucket+"/"+created+"/locks/*")
	}
	if prefix != "" {
		objects = "arn:aws:s3:::" + bucket + "/" + prefix + "/*"
		locks = []string{"arn:aws:s3:::" + bucket + "/" + prefix + "/locks/*"}
	}
	type statement struct {
		Effect   string   `json:"Effect"`
		Action   []string `json:"Action"`
		Resource []string `json:"Resource"`
	}
	doc := struct {
		Version   string      `json:"Version"`
		Statement []statement `json:"Statement"`
	}{"2012-10-17", []statement{
		{"Allow", []string{"s3:ListBucket", "s3:GetBucketLocation", "s3:GetBucketObjectLockConfiguration"}, []string{"arn:aws:s3:::" + bucket}},
		{"Allow", []string{"s3:GetObject", "s3:PutObject"}, []string{objects}},
		{"Allow", []string{"s3:DeleteObject", "s3:AbortMultipartUpload"}, locks},
	}}
	out, _ := json.Marshal(doc)
	return out
}
