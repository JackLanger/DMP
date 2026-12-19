# CI and release

The Tests and release workflow runs project tests, integration checks, and
Qodana for pull requests and merge-queue entries. Pushes do not start a
separate run.

GitHub Actions alone cannot prevent a merge. Configure branch protection or
rulesets to require the relevant checks before merging, including Qodana and
the integration check. Apply the rule to administrators and bypass roles too
if those users must also be blocked.

Merging a pull request into `main` starts a separate run of the same workflow.
This run does not repeat the checks. It waits up to one hour for the latest
pre-merge PR run to finish successfully, downloads its FileServer and Portal
builds, and builds and publishes the three container images. Failed or missing
checks prevent publishing. Unmerged closures and merges into other branches do
not publish.
