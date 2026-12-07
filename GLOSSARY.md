# PodGents Glossary

Platform terms and their single agreed meaning. Also available in Simplified Chinese: [GLOSSARY.zh-CN.md](GLOSSARY.zh-CN.md).

## Collaboration

**Agent**: a non-human member with its own role and configuration that participates in collaboration
and handles work; it belongs to one workspace.

**Archived agent**: an agent hidden from the agent list; configuration, versions and grants are
retained and it can be restored at any time.

**Bot**: an always-on operating mode layered onto an existing agent. It sleeps by default and wakes
on demand for direct messages, scheduled routines, follow-ups, heartbeats or alerts. Disabling Bot
mode returns the agent to normal collaboration while keeping its home topic, memory and open work.

**Bot home topic**: the dedicated long-lived topic bound to a bot. It stays out of the standard
topic list by default, matches the agent's public or private visibility, and triggers the bot
directly when a user posts a message without an explicit mention.

**Bot memory**: a compact, user- and bot-editable Markdown note persisted for a bot across runs and
machines.

**Open work**: a bot's persistent list of tracked follow-up tasks (open, done or cancelled) with
optional due and follow-up times.

**Wakeup**: one scheduled, executed, silent or skipped activation of a bot from a follow-up,
routine, heartbeat, alert or manual wake. Autonomous wakeups act under the delegated user's
personal grants and stay silent when there is nothing substantive to report.

**Follow-up**: a delayed one-time wakeup a user or bot schedules for a future time, optionally
linked to an open work item. If the linked item is already closed when due, the follow-up is
skipped without running the agent.

**Quiet hours**: a recurring daily window in a chosen time zone during which autonomous bot wakeups
are skipped. Direct user messages and manual wakes still wake the bot immediately.

**Delegated user**: the workspace member whose personal grants authorize a bot's autonomous
wakeups. Direct human messages in a public bot's home topic still run under the speaker's own
grants.

**Topic**: the room where a user and agents discuss and collaborate on one piece of work.

**Topic participant**: a user or agent that has joined a topic.

**Public topic**: a topic any member of the workspace can read and post in. Posting adds the user as a
participant.

**Directed reply**: a mode where a normal message triggers the mentioned agent. A work group's
configured first handler and automatic handoffs can still trigger on their own.

**Free discussion**: a mode where participating agents receive new messages from users or other agents
and decide for themselves whether to reply.

**Discussion silence**: all participating agents have processed the current message and none has more
to say, with no running or queued work. It does not mean the topic is done.

**End round**: the user stops automatic replies for the current round. Agents already running finish
their run; topic status is unchanged.

**Topic creator**: the user or agent that created the topic.

**Invitation link**: a join entry an administrator creates and shares. The invitee signs in or
registers and then decides whether to join; the link works until revoked or expired.

**Discussion round**: the scope formed by one user message and the automatic replies that follow it in
a topic. It is managed separately from topic status.

**Subtopic**: a room under a parent topic for a narrower piece of work. The creator names the owner and
participants; visibility always matches the parent. A new subtopic starts unstarted: background and
messages are stored without triggering agents.

**Start subtopic**: the creator, owner or a participant explicitly opens the subtopic, starting one
round and dispatching the first work item. Starting does not change topic status.

**Subtopic feedback**: when a subtopic reaches a terminal state, goes quiet for the round or fails, the
parent gets a system notice mentioning its creator. It reports the fact only, never copies the body.

**Topic resource**: a traceable item produced in a topic, including files referenced by messages and
links found in message bodies, ordered by latest mention. More kinds may be added later.

**Topic status**: a freely editable progress marker (todo, in progress, awaiting feedback, done,
cancelled). It does not control agent execution.

**Work group**: a unit of agents with an agreed way of collaborating, storing a roster, group prompt,
first handler and ordered collaboration rules.

**Collaboration rule**: an ordered handoff decision table in a work group: which outcome or condition
goes to whom, who decides, or who ends. Outcome rules win over natural-language conditions, and the
`otherwise` rule must come last.

**Handoff outcome**: the result label an agent declares during a handoff (for example "needs review" or
"blocked"). Group rules pick the next handler; the agent does not pick the target itself.

**Routing decision**: a record of one rule evaluation: matched rule, outcome, action, target, decision
source (agent, model or rule) and input summary.

**Automation**: a repeatable orchestration of a trigger and steps. Steps can be agent tasks, handoffs,
natural-language conditions, loops or loop breaks; triggers can be manual, scheduled or work-group
events. When bound to a work group, agent steps can select an executor by first handler, named member
or group rule; handoff steps reuse the same rules; a group rule can also run an automation directly.

**Step**: a node in an automation. Agent steps, handoff steps, conditions and loops can nest steps; a
loop break is valid only inside a loop.

**Trigger**: how an automation starts: manual, five-field cron, one-time moment or fixed interval. The
control plane materializes the next scheduled time.

**Run record**: the facts of one automation execution: trigger source, overall result, and each step's
state, input and output (including loop iterations).

**Hidden run topic**: a run topic an automation chooses not to list. It is absent from the topic list
but still opens from the run record.

**Public agent**: an agent available to other users in the same workspace; calls run with the invoker's
own grants.

**Private agent**: an agent only its creator can use.

**Run**: one execution attempt by an agent to handle topic input, recording the tool, context, process
and result.

**Official runtime**: a runtime whose executor and bundled Pi are provided by the platform. Agents that
use it need no machine; model endpoints come from the workspace model service. It updates with the
image and is disabled by default.

**Local runtime**: the daemon and Pi bundled with the desktop app, registered as one machine belonging
to the user. When an agent does not name a machine, it runs the user's private agents. The device is
also a normal workspace machine that can be bound to locally installed tools; it updates with the
desktop app and does not touch the user's own Pi installation.

**Model service**: a workspace-configured model endpoint with base URL, protocol, model list and a
write-only key, used by the official runtime.

**Model quota**: a workspace limit on model-service usage over a rolling window, either per member or
shared by the whole workspace. Official and local runtime runs both count; once the limit is reached,
new runs are not claimed and existing runs are unaffected.

## Management

**Workspace**: the ownership and isolation boundary for all platform resources.

**Project**: a work collection that groups related topics and apps; one app can belong to several
projects.

**App**: the delivery object that owns builds, configuration, container deployment and release history.
It is not duplicated when linked to multiple projects.

**App version**: a container image version an app can deploy, produced from a repository build or
selected from an existing image.

**Release**: the process and result of one version change in a given environment, including the
deployed version and target scope.

**Environment**: a reusable set of deployment resources in a workspace, linked to one or more clusters
and shared by projects and apps.

**App environment config**: the configuration of one app in one environment, including runtime
parameters and environment variables.

**Config version**: one saved app environment configuration, containing image, runtime parameters,
variables, secret references and the target-scope snapshot. Saving and taking effect are different
states; variables are not versioned on their own, and variable history is a view of the config-version
timeline.

**Config sync**: copying selected runtime parameters, variables, secret references or the image from one
config version into another environment, appended as a new config version there. The source is
unchanged and nothing is released automatically.

**Release snapshot**: the fixed record of the image, config version, secret references and target scope
actually used by one release.

**Target scope**: the set of all or some clusters an app selects in an environment; later releases
reuse it after saving.

**Ingress**: the domain, path and HTTPS access configured for an app in an environment.

**Machine**: a computer or server that runs the daemon and is registered with the platform. Its display
name is editable; its hostname stays as reported at enrollment. The desktop local runtime is also a
machine in the same list, owned by the user who registered it. One computer has one machine record that
survives daemon replacement.
_Avoid_: node (it means a Kubernetes resource)

**Node**: a Kubernetes node that carries control-plane or container workloads in a cluster.

**Cluster**: a Kubernetes resource unit managing a set of nodes, either adopted or bootstrapped on a
connected server.

**SSH gateway**: an optional SSH entry on the control plane that uses a platform token as the password
and routes by the target encoded in the username to a machine daemon for machine terminals or to the
Kubernetes exec API for pod terminals.
_Avoid_: bastion (the gateway is not a general-purpose jump host; the target must be registered)

**Terminal session**: an interactive shell or single command running on a machine or in a cluster pod.
The platform records initiator, target and exit status and never retains terminal output.

## Authorization

**User role**: a user's role in a workspace, which determines their permission set. Built-in roles are
superadmin, admin and member; custom roles are also supported.

**Superadmin**: the workspace's highest manager, responsible for workspace settings, admin appointment
and workspace deletion.

**Admin**: a user responsible for day-to-day members, apps and infrastructure in a workspace.

**Member**: a user who collaborates in the workspace and acts on resources according to their role's
permission set and their app grants.

**App grant**: a member's eligibility to act on a specific app. App-scoped permission points always
require the matching app grant.

**Custom role**: a named permission set created by an administrator. It stays at the member tier and can
be assigned to members.

**Role permission set**: the permission points a role contains, deciding which operations a member can
perform. Built-in roles are derived from the contract in real time; custom roles use their saved points.

**Role assignment**: assigning a built-in or custom role to a member. The assigner cannot grant a role
that exceeds their own permission set; appointing admins remains a superadmin action.

**Permission point**: one individually grantable operation capability.

**Permission category**: a group of related permission points by business meaning.

**Personal grant**: the list of operations one user allows one agent to perform on their behalf, stored
per (agent, user). A grant applies only to its owner; the creator's and other users' grants are
invisible to each other and never apply. Selectable points never exceed the user's own role.

**Pre-granted permission**: a point the user has already checked in their own personal grant, runnable
without a temporary elevation request.

**Single-use elevation request**: a request for temporary authorization for one specific operation when
a personal grant lacks an elevatable point. A user holding the matching capability approves or rejects
it, and no long-term grant changes. Insufficient role or app authorization never produces an elevation
request.
