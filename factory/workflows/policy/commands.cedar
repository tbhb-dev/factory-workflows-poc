// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

@id("operator-commands")
permit (principal in Factory::Role::"operator", action in [Factory::Action::"HoldWork", Factory::Action::"ReleaseHold", Factory::Action::"HandBack", Factory::Action::"ClosePR"], resource);

@id("session-stops")
permit (principal is Factory::Session, action in [Factory::Action::"HoldWork", Factory::Action::"HandBack"], resource);

@id("opt-out-label")
permit (principal is Factory::Person, action == Factory::Action::"HandBack", resource is Factory::PR)
when { context.trigger == "opt_out_label" };

@id("fault-to-owner")
@disposition("report_owner")
permit (principal, action == Factory::Action::"HandleFault", resource)
when { (principal == Factory::Workflow::"pr" || principal == Factory::Workflow::"build") && context.has_owner };

@id("fault-to-incident")
@disposition("incident")
permit (principal, action == Factory::Action::"HandleFault", resource)
when { !context.has_owner };

@id("incident-resolves")
permit (principal == Factory::Workflow::"incident", action == Factory::Action::"ReleaseHold", resource)
when { context.hold == "incident" };
