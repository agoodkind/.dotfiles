package githook

import (
	"context"
	"errors"
	"io"
	"os"
)

const (
	preparingState = "preparing"
	preparedState  = "prepared"
)

const (
	branchPolicyKey       = "DOTS_BRANCH_POLICY"
	protectedBranchPolicy = "protected"
	noBranchPolicy        = "none"
)

var (
	errUnknownCheckout     = errors.New("cannot identify the worktree for the proposed HEAD change")
	errUnknownBranchPolicy = errors.New("set DOTS_BRANCH_POLICY to protected or none")
)

// ReferenceTransaction checks Git reference updates before Git commits them.
//
// Git supplies the transaction state and writes each update to stdin.
//
// Example:
//
//	if err := githook.ReferenceTransaction(ctx, state, stdin); err != nil {
//		return err
//	}
func ReferenceTransaction(ctx context.Context, state string, stdin io.Reader) error {
	if state != preparingState && state != preparedState {
		return nil
	}

	if state == preparingState && !harnessActive() {
		return nil
	}

	policy := os.Getenv(branchPolicyKey)
	if policy != protectedBranchPolicy && policy != noBranchPolicy {
		return errUnknownBranchPolicy
	}

	protected := policy == protectedBranchPolicy

	updates, err := readRefUpdates(ctx, stdin)
	if err != nil {
		return err
	}

	for _, update := range updates {
		if protected && state == preparingState && isStashRef(update.refName) {
			if err := applyStashUpdate(ctx); err != nil {
				return err
			}
		}

		if state == preparedState && update.refName == headRef {
			if err := applyHeadUpdate(ctx, update, protected); err != nil {
				return err
			}
		}
	}

	return nil
}

func applyStashUpdate(ctx context.Context) error {
	layout := inspectRepo(ctx)
	if layout.primary && primaryMutationsBlocked(ctx) {
		return refuse(msgPrimaryStash, hintPrimaryStash)
	}

	return nil
}

func applyHeadUpdate(ctx context.Context, update refUpdate, protected bool) error {
	if worktreePath, created := newWorktreePath(ctx, update); created {
		return applyNewWorktree(ctx, worktreePath, update, protected)
	}

	if !protected || !checkoutHarnessActive() {
		return nil
	}

	layout := inspectRepo(ctx)
	if !layout.ready {
		return errUnknownCheckout
	}

	target, symbolic := branchFromSymbolicValue(update.newValue)
	if symbolic {
		return applySymbolicHead(ctx, layout, target)
	}

	if !layout.primary || pinnedSubmoduleCheckout(ctx, update.newValue) {
		return nil
	}

	if update.oldValue == update.newValue && !isZeroOID(update.newValue) {
		if _, attached := currentBranch(ctx); !attached {
			return nil
		}
	}

	return refuse(msgLeaveDefault, hintLeaveDefault)
}

func applySymbolicHead(ctx context.Context, layout repoLayout, target string) error {
	defaultName, err := checkoutDefaultBranch(ctx)
	if err != nil {
		return err
	}

	if layout.primary && target != defaultName {
		return refuse(msgLeaveDefault, hintLeaveDefault)
	}

	if !layout.primary && target == defaultName {
		return refuse(msgLinkedDefault, hintLinkedDefault)
	}

	return nil
}

// PreRebase checks whether an agent may rebase this checkout.
//
// Git stops the rebase when the check returns an error.
//
// Example:
//
//	if err := githook.PreRebase(ctx); err != nil {
//		return err
//	}
func PreRebase(ctx context.Context) error {
	if !harnessActive() {
		return nil
	}

	layout := inspectRepo(ctx)
	if !layout.ready {
		return nil
	}

	if layout.primary && primaryMutationsBlocked(ctx) {
		return refuse(msgPrimaryWrite, hintPrimaryWrite)
	}

	return nil
}
