// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

@id("attach-respects-opt-out")
@reason("the PR carries the label skip_workflow")
forbid (principal, action == Factory::Action::"StartBuild", resource)
when { context.build_reason == "attach" && context has pr_opted_out && context.pr_opted_out };

@id("split-agent-prs")
permit (principal is Factory::Run, action == Factory::Action::"SplitPR", resource)
when { principal.purpose == "sizing" && resource.author_kind == "agent" };

@id("size-override")
permit (principal is Factory::Run, action == Factory::Action::"OverrideSizeLimit", resource)
when { principal.purpose == "sizing" && principal.family != resource.maker_family };
