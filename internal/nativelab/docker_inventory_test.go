//go:build linux && amd64

package nativelab

import (
	"context"
	"os"
	"testing"
	"time"

	"ur-backupos/internal/dockeradapter"
)

// The Docker application inventory evidence: the pinned docker CLI against
// the rootless Podman socket (the Docker-compatible API) with the typed
// inventory commands. The inventory is a finding, never an execution
// permission.
func TestNativeDockerApplicationInventory(t *testing.T) {
	binaryPath := os.Getenv("URBACKUPOS_TEST_DOCKER_BIN")
	digest := os.Getenv("URBACKUPOS_TEST_DOCKER_SHA256")
	socket := os.Getenv("URBACKUPOS_TEST_DOCKER_SOCKET")
	if binaryPath == "" || digest == "" || socket == "" {
		t.Skip("no docker CLI fixture provided")
	}
	adapter, err := dockeradapter.Open(binaryPath, digest, socket)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := adapter.Inventory(context.Background(), time.Minute)
	if err != nil {
		t.Fatal("inventory rejected", err)
	}
	// The typed inventory parsed the engine's four ls commands; the
	// containers, images, networks and volumes are bounded findings.
	t.Logf("inventory: %d containers, %d images, %d networks, %d volumes",
		len(inventory.Containers), len(inventory.Images), len(inventory.Networks), len(inventory.Volumes))
	for _, image := range inventory.Images {
		if image.ID == "" {
			t.Fatal("image without identifier")
		}
	}
}
