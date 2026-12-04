# Read the bounded Elite Dangerous session Journal tail

This internal finite observation selects the most recently modified
Journal.*.log under the declared Saved Games root and reads at most 256 KiB /
128 complete tail records. It returns only the latest LoadGame timestamp and
GameMode and the latest Shutdown timestamp, together with read provenance.
It does not return commander, account, group, credits, ship, or arbitrary
Journal fields and has no write or input permissions.

ABSENT means no matching Journal file was listed. AVAILABLE with null session
fields means the bounded tail contains no corresponding event; it is not
evidence that the current game is in any particular mode. Callers must compare
the event timestamps with their own transition baseline and require independent
current game evidence. File and infrastructure failures remain terminal.
