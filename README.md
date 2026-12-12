# EvalSpan

**One test suite. Multiple harnesses.**

EvalSpan is an open-source project for testing how [skills](https://agentskills.io/) and agents behave when you switch models, change coding harnesses or edit instructions.

> **Status: product discovery.** There's no release to install yet. We're looking for real cases where a skill or agent behaved differently than expected.

## Should you switch models?

Imagine a research skill that tells an agent to answer simple questions directly. After a model upgrade the answers still look right, but the agent now delegates nearly every question. Did the model change, did the skill stop loading, or did an instruction start getting in the way?

We want you to be able to run the same task with and without the skill, see which agent did the work and compare the evidence across versions. For a dedicated agent such as a reviewer, you could give it the same assignment before and after an instruction change and check which defects it caught or missed.

## What we're aiming for

- **Real coding environments.** Start by testing what's possible with pi, Codex CLI and Claude Code, using supported subscription sign-ins for both execution and grading.
- **One result for people and agents.** Investigate failures side by side in a local dashboard, or retrieve the same evidence through a CLI with versioned JSON output. Share a Markdown report without sharing a raw transcript.
- **Local control.** Keep cases in version control and results on your machine. No mandatory hosted dashboard or EvalSpan account. Remote model calls still send data to the selected provider.

The [product brief](docs/product-brief.md) describes the proposed workflow, trade-offs and what we need to prove before choosing a runner.

## Bring a case

What changed, what did you expect, and what evidence would have helped you decide whether to switch? [See how to contribute a safe example](CONTRIBUTING.md) or [open an issue](https://github.com/ivanhxlabs/evalspan/issues/new).

An [IvanHX Labs](https://github.com/ivanhxlabs) project, licensed under [Apache 2.0](LICENSE).
