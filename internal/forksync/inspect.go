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

// Inspect reads the two default branch heads and compares the pinned commits.
func Inspect(ctx context.Context, client *githubx.AppClient, token string, fork githubx.ForkDetails) (Inspection, error) {
	if !fork.Fork || fork.ID <= 0 || fork.Parent == nil || fork.Parent.ID <= 0 || fork.Parent.ID == fork.ID {
		return Inspection{}, errors.New("fork lacks a valid direct parent")
	}

	forkHead, err := client.GetBranchHead(ctx, token, fork.FullName, fork.DefaultBranch)
	if err != nil {
		return Inspection{}, fmt.Errorf("fork branch: %w", err)
	}
	parentHead, err := client.GetBranchHead(ctx, token, fork.Parent.FullName, fork.Parent.DefaultBranch)
	if err != nil {
		return Inspection{}, fmt.Errorf("parent branch: %w", err)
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
