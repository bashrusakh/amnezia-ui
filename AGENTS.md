# Repository rules

## Markdown documentation

These rules apply to contributors and reviewers writing or changing the README, guides, contracts and other Markdown in this repository. Choose the patterns that fit the page. A short answer can stand alone.

### Start with the reader’s question

| Document | What readers should find first |
| --- | --- |
| README | What this project or component does, who needs it and the shortest working path to a first result. Link to the full guides. |
| Guide | The outcome, prerequisites and how to choose a path. Put the common case first and separate alternatives where the steps diverge. |
| Reference or contract | Scope and a way to find the relevant term, setting or rule. Keep defaults, constraints, exceptions and examples beside the item they qualify. |
| Troubleshooting | The observable symptom, a check that distinguishes likely causes, the corrective action and how to confirm recovery. |
| Design note | The problem, the decision and its consequences. Follow with the trade-offs. |
| Change record | What changed, who is affected and any action they need to take. |

### Make the page easy to scan

- Give each section one job. Use headings that name the task or subject, short paragraphs for explanations and bullets for independent points.
- On long pages, group jump links by reader goal. Use compact tables for choices or lookups.
- Move rare cases and background below the main path, behind a link or into expandable details where supported.
- Number dependent steps. Put warnings before the risky action. Keep required decisions, safety limits and recovery prerequisites visible.
- Put copyable commands and configuration in language-tagged fences. State where to run them, mark placeholders and separate expected output from input. Give an observable success check.

For example, separate a first start from recreating an existing container. Show how to identify the persistent state directory before the replacement step.

### Review the rendered change

- Verify commands, defaults and examples against the implementation. Update the authoritative page with the change and link to it elsewhere.
- Scan the opening and headings. Can you find the right task or rule without reading unrelated sections?
- Follow the changed path. Check that the reader can identify its limits, exceptions and expected result.
- Verify links, tables, nested lists and code blocks. Keep published anchors working when moving or renaming sections.
