// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

@id("pr-opt-out")
@reason("the PR carries the label skip_workflow")
forbid (principal, action == Factory::Action::"AdmitPR", resource)
when { context.pr.labels.contains("skip_workflow") };

@id("admit-pr-by-share")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"AdmitPR", resource)
when { resource.author_kind != "bot" && context.canary.bucket < context.canary.share };

@id("admit-pr-renovate")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"AdmitPR", resource)
when { resource.author == "tbhb-dev-renovate[bot]" && context.canary.bucket < context.canary.bot_share };

@id("admit-pr-spike-app")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"AdmitPR", resource)
when { resource.author == "tbhb-dev-factory-workflows-spike[bot]" && context.canary.bucket < context.canary.bot_share };

@id("review-tier-1")
@review_tier("1")
@exclude_family("maker")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"ReviewPR", resource)
unless { resource.author_kind == "bot" && !context.pr.path_classes.isEmpty() && ["lockfile", "digest_pin"].containsAll(context.pr.path_classes) };

@id("review-tier-0")
@review_tier("0")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"ReviewPR", resource)
when { resource.author_kind == "bot" && !context.pr.path_classes.isEmpty() && ["lockfile", "digest_pin"].containsAll(context.pr.path_classes) };

@id("fix-owned-and-people")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"FixPR", resource)
when { resource.author_kind != "bot" };

@id("fix-bot-base-only")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"FixPR", resource)
when { resource.author_kind == "bot" && context.fix_reason == "base" };

@id("carry-approval")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"CarryApproval", resource)
when { context.judged_head != "" && context.patch_unchanged && context.base_merge_clean };

@id("merge-reviewed")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"MergePR", resource)
when {
  context.verdict == "GO" && context.judged_head == context.pr.head &&
  context.approved_at_head && context.pr.ci == "green" &&
  (context.policy_change != "widens" || context.approvals.contains("operator"))
};

@id("merge-tier-0")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"MergePR", resource)
when {
  context.review_tier_used == 0 && context.judged_head == context.pr.head &&
  context.approved_at_head && context.pr.ci == "green" && context.policy_change == "none"
};

@id("tier-0-never-protected")
@reason("tier 0 never covers policy, CI configuration, workflow code, or go.mod")
forbid (principal, action == Factory::Action::"MergePR", resource)
when { context.review_tier_used == 0 && context.pr.path_classes.containsAny(["policy", "ci_config", "workflow_code", "go_mod"]) };

@id("preview-within-cap")
permit (principal == Factory::Workflow::"pr", action == Factory::Action::"StartPreview", resource)
when { context.preview_declared && context.slots_used < context.slot_cap };
