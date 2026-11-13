// Package docker wraps the Docker Engine API calls touchstone needs.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
)

// Paths and user inside every run container.
const (
	User      = "agent"
	Home      = "/home/agent"
	Workspace = "/workspace"
	// Label marks run containers; its value is the eval's id.
	Label = "touchstone.eval"
)

// Client talks to the Docker daemon named by the DOCKER_* env vars.
type Client struct{ api *client.Client }

// New returns a client. It does not contact the daemon.
func New() (*Client, error) {
	api, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return &Client{api: api}, nil
}

// Ping checks that the daemon is reachable.
func (c *Client) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := c.api.Ping(ctx)
	return err
}

// Build builds the image tag from a tar build context holding dockerfile, reusing cached
// layers, and returns the image ID.
func (c *Client) Build(ctx context.Context, tag string, buildContext []byte, dockerfile string, args map[string]*string) (string, error) {
	resp, err := c.api.ImageBuild(ctx, bytes.NewReader(buildContext), build.ImageBuildOptions{
		Tags: []string{tag}, Dockerfile: dockerfile, BuildArgs: args, Remove: true, ForceRemove: true,
	})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var id string
	var tail []string
	dec := json.NewDecoder(resp.Body)
	for {
		var msg struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
			Aux    struct {
				ID string `json:"ID"`
			} `json:"aux"`
		}
		if err := dec.Decode(&msg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", err
		}
		if msg.Error != "" {
			return "", fmt.Errorf("%s\n%s", strings.Join(tail, "\n"), msg.Error)
		}
		if msg.Aux.ID != "" {
			id = msg.Aux.ID
		}
		for line := range strings.SplitSeq(strings.TrimRight(msg.Stream, "\n"), "\n") {
			if strings.TrimSpace(line) != "" {
				tail = append(tail, line)
			}
		}
		if len(tail) > 20 {
			tail = tail[len(tail)-20:]
		}
	}
	if id == "" {
		return "", fmt.Errorf("build of %s reported no image ID\n%s", tag, strings.Join(tail, "\n"))
	}
	return id, nil
}

// Images returns the IDs of all local images, intermediate ones included.
func (c *Client) Images(ctx context.Context) (map[string]bool, error) {
	list, err := c.api.ImageList(ctx, image.ListOptions{All: true})
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(list))
	for _, img := range list {
		ids[img.ID] = true
	}
	return ids, nil
}

// Start creates and starts a hardened run container that idles until removed.
func (c *Client) Start(ctx context.Context, image string, env []string, evalID string) (string, error) {
	pids := int64(512)
	resp, err := c.api.ContainerCreate(ctx, &container.Config{
		Image:      image,
		User:       User,
		Env:        env,
		WorkingDir: Workspace,
		Entrypoint: []string{"sleep"},
		Cmd:        []string{"infinity"},
		StopSignal: "SIGKILL", // sleep as PID 1 ignores SIGTERM; don't wait for it on removal
		Labels:     map[string]string{Label: evalID},
	}, &container.HostConfig{
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{"no-new-privileges"},
		ReadonlyRootfs: true,
		Tmpfs:          map[string]string{"/tmp": "rw,exec,nosuid,mode=1777"},
		Mounts: []mount.Mount{
			{Type: mount.TypeVolume, Target: Workspace},
			{Type: mount.TypeVolume, Target: Home},
		},
		Resources: container.Resources{NanoCPUs: 2e9, Memory: 4 << 30, MemorySwap: 4 << 30, PidsLimit: &pids},
	}, nil, nil, "")
	if err != nil {
		return "", err
	}
	if err := c.api.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		_ = c.Remove(resp.ID)
		return "", err
	}
	return resp.ID, nil
}

// Exec runs cmd in the container as the run user and returns its exit code.
// When ctx ends first, it returns ctx's error; the process may still be running.
func (c *Client) Exec(ctx context.Context, id string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	ex, err := c.api.ContainerExecCreate(ctx, id, container.ExecOptions{
		Cmd: cmd, AttachStdin: stdin != nil, AttachStdout: true, AttachStderr: true,
	})
	if err != nil {
		return -1, err
	}
	att, err := c.api.ContainerExecAttach(ctx, ex.ID, container.ExecAttachOptions{})
	if err != nil {
		return -1, err
	}
	defer att.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			att.Close()
		case <-done:
		}
	}()
	if stdin != nil {
		go func() {
			_, _ = io.Copy(att.Conn, stdin)
			_ = att.CloseWrite()
		}()
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	_, err = stdcopy.StdCopy(stdout, stderr, att.Reader)
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	if err != nil {
		return -1, err
	}
	for {
		insp, err := c.api.ContainerExecInspect(ctx, ex.ID)
		if err != nil || !insp.Running {
			return insp.ExitCode, err
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Remove force-removes a container and its volumes. It works after ctx cancellation.
func (c *Client) Remove(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := c.api.ContainerRemove(ctx, id, container.RemoveOptions{Force: true, RemoveVolumes: true})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

// Containers lists the ids of run containers of evalID, or of any eval when evalID is "".
func (c *Client) Containers(ctx context.Context, evalID string) ([]string, error) {
	label := Label
	if evalID != "" {
		label += "=" + evalID
	}
	list, err := c.api.ContainerList(ctx, container.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("label", label))})
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(list))
	for i, ctr := range list {
		ids[i] = ctr.ID
	}
	return ids, nil
}

// RemoveAll removes every run container of evalID.
func (c *Client) RemoveAll(evalID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ids, err := c.Containers(ctx, evalID)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		errs = append(errs, c.Remove(id))
	}
	return errors.Join(errs...)
}
