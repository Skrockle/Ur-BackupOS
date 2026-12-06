package server

import (
	"context"
	"testing"
)

func TestInitializeLocalJobsRequiresLocalSectionWithoutS3(t *testing.T) {
	if InitializeLocalJobs(context.Background(), Config{}) == nil {
		t.Fatal("missing local jobs section accepted")
	}
	if InitializeLocalJobs(context.Background(), Config{LocalJobs: &LocalJobs{S3: &LocalS3Jobs{}}}) == nil {
		t.Fatal("S3 section accepted")
	}
}
