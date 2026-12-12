// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

@id("admit-issue")
permit (principal == Factory::Workflow::"issue", action == Factory::Action::"AdmitIssue", resource)
when { context.work_designed && context.canary.bucket < context.canary.share };

@id("ready-from-person")
permit (principal is Factory::Person, action == Factory::Action::"SetReady", resource)
when { context.ready_gate_ok };

@id("ready-from-session")
permit (principal is Factory::Session, action == Factory::Action::"SetReady", resource)
when { context.ready_gate_ok && context.independent_review_ok };

@id("ready-from-refinement")
permit (principal is Factory::Run, action == Factory::Action::"SetReady", resource)
when { principal.purpose == "refinement" && context.ready_gate_ok };

@id("sub-issues-from-runs")
permit (principal is Factory::Run, action == Factory::Action::"CreateIssues", resource)
when { ["refinement", "closure"].contains(principal.purpose) && context.filed_as == "sub_issues" };

@id("prerequisites-from-refinement")
permit (principal is Factory::Run, action == Factory::Action::"CreateIssues", resource)
when { principal.purpose == "refinement" && context.filed_as == "prerequisites" };

@id("defect-from-checks")
permit (principal == Factory::Workflow::"issue", action == Factory::Action::"CreateIssues", resource)
when { context.filed_as == "defect" };

@id("build-types")
permit (principal, action == Factory::Action::"StartBuild", resource)
when { ["Feature", "Defect", "Chore", "Task", "Spike", "Research"].contains(resource.type) && (context.build_reason == "rework" || context.ready_gate_ok) };

@id("close-on-pass")
permit (principal == Factory::Workflow::"issue", action == Factory::Action::"CloseIssue", resource)
when { context.close_reason == "completed" && context.closure_result == "pass" && resource.type != "Initiative" };

@id("close-from-runs")
permit (principal is Factory::Run, action == Factory::Action::"CloseIssue", resource)
when {
  resource.type != "Initiative" &&
  ((principal.purpose == "refinement" && context.close_reason != "completed") ||
   (principal.purpose == "closure" && context.close_reason == "completed"))
};

@id("initiative-sign-off")
@independent_run("assessment")
permit (principal, action == Factory::Action::"CloseIssue", resource)
when {
  (principal == Factory::Workflow::"issue" || (principal is Factory::Run && principal.purpose == "closure")) &&
  resource.type == "Initiative" && context.close_reason == "completed" &&
  ["pass", "ambiguous"].contains(context.closure_result) && context.approvals.contains("operator")
};

@id("initiative-close-by-operator")
permit (principal in Factory::Role::"operator", action == Factory::Action::"CloseIssue", resource)
when { resource.type == "Initiative" && context.close_reason == "completed" && context.assessment_current };

@id("outcomes-from-runs")
permit (principal is Factory::Run, action == Factory::Action::"ApplyOutcome", resource)
when {
  (principal.purpose == "refinement" && ["needs_info", "blocked"].contains(context.outcome)) ||
  (principal.purpose == "closure" && context.outcome == "refine")
};

@id("change-with-approval")
permit (principal, action == Factory::Action::"ApplyChange", resource)
when { context.merged && context.approvals.contains("operator") };
