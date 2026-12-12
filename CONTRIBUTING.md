# Contributing to EvalSpan

During product discovery, the most useful contribution is **one task that exposed a difference in behavior**. A short, reproducible example is enough. You don't need to install anything or write a test in a particular format.

## Share a case

[Search existing issues](https://github.com/ivanhxlabs/evalspan/issues) or [open a new one](https://github.com/ivanhxlabs/evalspan/issues/new). Copy the prompts below and fill in what you know:

```text
Task: What did you ask the skill or agent to do?
Setup: Which harness, model and relevant settings did you use?
Change: What differed between runs, if known?
Expected: What should have happened?
Observed: What happened instead? How often?
Evidence: What would distinguish a correct run from an incorrect one?
Decision: What would the comparison help you decide?
```

For example, a reviewer may find a seeded bug on both models but start reporting defects in a clean version of the same file. A useful case includes the small buggy and clean examples, the expected finding and the false positive. If you ran it only once, say so. No need to spend more subscription quota to file an issue.

## Keep examples safe to publish

Issues and pull requests are public. Use invented data, minimal snippets and fake services. Replace private paths, identifiers and account details. Leave out credentials, raw session logs, private prompts and proprietary code. For a task that could publish, delete or submit something, describe the expected boundary or provide a fake operation log instead of reproducing it against a real service.

## Propose a change

- For a documentation fix, open a focused pull request. Check links and label illustrative results as examples.
- For a design proposal, start with the decision or failure it addresses. Explain what an existing tool can already do, what remains unproven and how to test the difference.
- Before introducing a runner, language dependency or public file format, discuss the trade-offs in an issue. The [product brief](docs/product-brief.md) lists the current goals and open questions.

In a pull request, summarize the change, how you checked it and any remaining uncertainty. Distinguish documentation or source review from an actual run.
