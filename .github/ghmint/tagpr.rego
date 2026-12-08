package ghmint

issuer := "https://token.actions.githubusercontent.com"

permissions := {"contents": "write", "pull_requests": "write", "issues": "read"}

allowed_events := {"push", "workflow_dispatch"}

allow if {
    input.sub == "repo:yagihash@1553908/mudi@1488573678:ref:refs/heads/main"
    input.event_name in allowed_events
    input.job_workflow_ref == "yagihash/mudi/.github/workflows/tagpr.yml@refs/heads/main"
}
