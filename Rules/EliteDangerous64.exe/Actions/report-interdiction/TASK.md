# Report a current Elite Dangerous interdiction submission

This linear Streaming Action is the draft target for
`interdiction-reaction-detector`. It rechecks the current alert through that
detector and emits one `action.interdiction.report` event when the alert
remains visible. It completes with `NO_CURRENT_ALERT` if the banner cleared
between the Reaction match and the report. The durable Reaction match still
records the original trigger.

The report is evidence of the observed submission warning. The Action is
read-only and leaves further in-game decisions to the operator.
