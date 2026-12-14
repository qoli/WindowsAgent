---
name: develop-windowsagent-rule-skill
description: Author, route and validate a local application Skill for an executable in a WindowsAgent checkout. Use for Harness workflows, offline analysis, API integrations and helpers.
---

# Develop a local Rule Skill

Read [Rules/AGENTS.md](../../../Rules/AGENTS.md). Select the exact executable
workspace. Review its guide and existing Skills for overlap. Ask for the
target when ambiguous. A draft request needs only the proposed entry and
routing changes.

1. Create `Rules/<exe>/Skills/<name>/SKILL.md`. Use the folder name verbatim
   as the YAML name, up to 64 lowercase letters or digits with single hyphens.
   Write a specific selection description within 1,024 characters and
   nonempty instructions. Distinguish offline inputs from live prerequisites.
2. Add a relative Markdown link to `Skills/<name>/SKILL.md` under the
   executable's local `AGENTS.md`. State the user intent beside it. Keep
   the root guide generic. Do not register Skills with Windows.
3. Keep references, scripts and assets relative. Document the interpreter,
   dependencies, inputs, outputs, failure behavior and any side effects.
   The executing Harness supplies private writable storage, credentials,
   working profiles and authorized API data. Never embed private material.
4. For Windows interaction require fresh foreground and installed capability
   checks. Route time-sensitive execution to
   [Action development](../develop-windowsagent-rule/SKILL.md). Keep approval
   and independent verification explicit.
5. From the checkout run `go run ./cmd/windows-rule skills <exe> --json`.
   Check the local name, description and route. Exercise a representative
   input and a failure case, including any helper. Verify guidance with
   [OpenCode](../../../docs/testing/opencode-black-box-acceptance-contract.md#opencode-command-profile).
   Use the acceptance profile's default model in both turns unless the user
   explicitly selects another model. If the provider is unavailable, report
   the blocker and stop. A Skill-only edit requires no Windows deployment.

For example, [character analysis](../../../Rules/PathOfExileSteam.exe/Skills/poe2-player-profile/SKILL.md)
includes a synthetic local input. A partial report must preserve its gaps.
