// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// The planner's gates (workflows/plan/policies.md). A pool is admitted by the canary share, like an issue.
@id("admit-plan")
permit (principal == Factory::Workflow::"plan", action == Factory::Action::"AdmitPlan", resource is Factory::PlanPool)
when { context.canary.bucket < context.canary.share };

// A planning run needs a brief digest and the plan profile.
@id("launch-plan")
permit (principal == Factory::Workflow::"plan", action == Factory::Action::"LaunchPlan", resource is Factory::PlanPool)
when { context.brief != "" && context.profile == "plan" };
