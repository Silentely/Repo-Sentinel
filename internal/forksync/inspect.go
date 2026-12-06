package forksync

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
)

type InspectionStatus string

const (
	AlreadyCurrent InspectionStatus = "already_current"
	Ahead          InspectionStatus = "ahead"
	Behind         InspectionStatus = "behind"
	Diverged       InspectionStatus = "diverged"
)

type Inspection struct {
	Status          InspectionStatus
	ForkSHA         string
	ParentSHA       string
	Ahead           int
	Behind          int
	Protected       bool
	ProtectionKnown bool
	WorkflowChanged bool
}

type branchPair struct {
	Source string
	Target string
}

var errUpstreamUnavailable = errors.New("fork lacks a valid direct parent")

type branchReadError struct {
	branch string
	source bool
	cause  error
}

func (err *branchReadError) Error() string {
	side := "fork"
	if err.source {
		side = "parent"
	}
	return fmt.Sprintf("%s branch %q: %v", side, err.branch, err.cause)
}

func (err *branchReadError) Unwrap() error { return err.cause }

func defaultBranches(fork githubx.ForkDetails) branchPair {
	pair := branchPair{Target: fork.DefaultBranch}
	if fork.Parent != nil {
		pair.Source = fork.Parent.DefaultBranch
	}
	return pair
}

// Inspect reads the two default branch heads and compares the pinned commits.
func Inspect(ctx context.Context, client *githubx.AppClient, token string, fork githubx.ForkDetails) (Inspection, error) {
	return inspectBranches(ctx, client, token, fork, defaultBranches(fork))
}

func inspectBranches(ctx context.Context, client *githubx.AppClient, token string, fork githubx.ForkDetails, branches branchPair) (Inspection, error) {
	if !fork.Fork || fork.ID <= 0 || fork.Parent == nil || fork.Parent.ID <= 0 || fork.Parent.ID == fork.ID {
		return Inspection{}, errUpstreamUnavailable
	}

	forkHead, err := client.GetBranchHead(ctx, token, fork.FullName, branches.Target)
	if err != nil {
		return Inspection{}, &branchReadError{branch: branches.Target, cause: err}
	}
	parentHead, err := client.GetBranchHead(ctx, token, fork.Parent.FullName, branches.Source)
	if err != nil {
		return Inspection{}, &branchReadError{branch: branches.Source, source: true, cause: err}
	}
	result := Inspection{
		ForkSHA:         forkHead.Commit.SHA,
		ParentSHA:       parentHead.Commit.SHA,
		Protected:       forkHead.Protected != nil && *forkHead.Protected,
		ProtectionKnown: forkHead.Protected != nil,
	}
	if result.ForkSHA == result.ParentSHA {
		result.Status = AlreadyCurrent
		return result, nil
	}

	comparison, err := client.CompareForkCommits(ctx, token, fork.FullName, result.ForkSHA, fork.Parent.FullName, result.ParentSHA)
	if err != nil {
		return result, fmt.Errorf("compare branch heads: %w", err)
	}
	result.Ahead, result.Behind = comparison.Behind, comparison.Ahead
	for _, file := range comparison.Files {
		if strings.HasPrefix(file.Filename, ".github/workflows/") || strings.HasPrefix(file.PreviousFilename, ".github/workflows/") {
			result.WorkflowChanged = true
			break
		}
	}
	switch {
	case comparison.Status == "ahead" && result.Ahead == 0 && result.Behind > 0:
		result.Status = Behind
	case comparison.Status == "behind" && result.Ahead > 0 && result.Behind == 0:
		result.Status = Ahead
	case comparison.Status == "diverged" && result.Ahead > 0 && result.Behind > 0:
		result.Status = Diverged
	default:
		return result, errors.New("inconsistent GitHub comparison")
	}
	return result, nil
}
