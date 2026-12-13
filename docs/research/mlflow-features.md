# Which MLflow features could improve EvalSpan’s first release?

Scope: feature scouting against the [EvalSpan product brief](../product-brief.md), not runner selection. Findings come from MLflow docs and public 3.18.0 source, not a live evaluation.

## 1. Paired comparison with drill-down — borrow

**MLflow:** In 3.18.0, pin a baseline, filter to improved or regressed examples, and open trace comparison to see changed steps and outputs. The trace viewer exposes a span tree, per-span inputs/outputs, tool calls, and exceptions ([release UI](https://mlflow.org/releases/3.18.0/#3-find-regressions-with-better-evaluation-and-trace-comparisons), [trace viewer](https://mlflow.org/docs/latest/genai/tracing/observe-with-traces/ui/#browsing-single-trace)). Separately, the experimental `compare_evaluations()` API pairs by evaluation request ID, then tries a root-input hash for remaining rows. Ambiguous keys aren't paired at that step. `paired_rows` exposes both trace IDs and per-scorer deltas; fewer than six comparable pairs yields `insufficient_pairs` for that scorer ([pinned pairing code](https://github.com/mlflow/mlflow/blob/b900a0d892e3063fe65a08376fe5e69cc254454e/mlflow/genai/evaluation/comparison/utils.py), [pinned comparison code](https://github.com/mlflow/mlflow/blob/b900a0d892e3063fe65a08376fe5e69cc254454e/mlflow/genai/evaluation/comparison/comparison.py)).

**EvalSpan:** Borrow baseline → changed check → evidence on both sides. Pair on explicit case/fixture revision and planned trial identity, not prompt text; repeated trials can share inputs. Show unmatched trials and configuration differences. Don’t adopt MLflow’s pair threshold as an upgrade rule: a single authorization failure is actionable without statistical significance, and a small sample alone doesn't justify an upgrade verdict.

## 2. Search and lookup by ID — borrow; optional local viewer

**MLflow:** UI and SDK share filters for run, trace status, tags, spans and assessments. The client supports page tokens and `get_trace(trace_id)`. Full-text `trace.text` search is OSS SQLAlchemy-only; legacy FileStore search is limited. The OSS server/UI can run on localhost with SQLite and local artifacts, without a hosted account ([search guide](https://mlflow.org/docs/latest/genai/tracing/search-traces/), [client lookup](https://mlflow.org/docs/latest/api_reference/python_api/mlflow.client.html#mlflow.client.MlflowClient.get_trace), [self-hosting](https://mlflow.org/docs/latest/self-hosting/)).

**EvalSpan:** Borrow structured regression filters and stable IDs: JSON lists matching trials, then fetches just the cited evidence that the dashboard and Markdown point to. Skip a query DSL/full-text index initially. Consider opt-in export of redacted spans to an existing local MLflow viewer (its [ingest guide](https://mlflow.org/docs/latest/genai/tracing/opentelemetry/ingest/) documents OTLP/HTTP), not a required server. Verify attribution survives export and [disable MLflow telemetry](https://mlflow.org/docs/latest/community/usage-tracking/) before calling that path local-only.

## 3. Expectations are not results — borrow

**MLflow:** An expectation records ground truth; feedback records a quality judgment with value or error, optional rationale, and human/code/judge provenance. Either can target a trace or a span. The trace UI also permits manual annotation ([pinned assessment API](https://github.com/mlflow/mlflow/blob/b900a0d892e3063fe65a08376fe5e69cc254454e/mlflow/tracing/assessment.py), [annotation UI](https://mlflow.org/docs/latest/genai/eval-monitor/running-evaluation/traces/#annotate-traces-with-ground-truth-and-manual-feedbacks)).

**EvalSpan:** Keep versioned expectations separate from observations and grader outputs. Show grader identity, rationale and evidence IDs per check. Missing actor attribution is inconclusive; a grader error is not agent misconduct; a tool request isn't proof of execution.

## 4. Turn a failure into a test — borrow the handoff, skip the database as authority

**MLflow:** Select traces → **Actions → Add to evaluation dataset**, or use `merge_records()` with traces. Dataset records can retain source trace provenance; identical input hashes merge expectations/tags. Managed datasets need SQL (local SQLite works; FileStore doesn't) ([UI workflow](https://mlflow.org/docs/latest/genai/datasets/#create-or-update-a-dataset-using-the-ui), [SDK records](https://mlflow.org/docs/latest/genai/datasets/sdk-guide/), [storage and identity](https://mlflow.org/docs/latest/genai/concepts/evaluation-datasets/)).

**EvalSpan:** Suggest a draft case from a saved failure, with redacted provenance, fixture reference and an editable expectation. Review the file diff before adoption. A bad observed result is a negative example, not ground truth; identical prompts can test different workspace states or permissions.

## 5. Grade saved evidence without a harness rerun — borrow

**MLflow:** `evaluate()` accepts saved outputs for field checks or a DataFrame containing actual `Trace` objects for span-aware checks, without `predict_fn`. Custom code scorers can return rationale without calling a model. Re-scoring with a model judge still invokes inference: the documented built-in default outside Databricks is OpenAI, and direct OpenAI judging requires an API key ([pinned evaluator](https://github.com/mlflow/mlflow/blob/b900a0d892e3063fe65a08376fe5e69cc254454e/mlflow/genai/evaluation/base.py), [custom scorers](https://mlflow.org/docs/latest/genai/eval-monitor/scorers/custom/), [judge default](https://mlflow.org/docs/latest/api_reference/python_api/mlflow.environment_variables.html#mlflow.environment_variables.MLFLOW_GENAI_JUDGE_DEFAULT_MODEL), [provider setup](https://mlflow.org/docs/latest/genai/eval-monitor/scorers/llm-judge/custom-judges/supported-models/#direct-model-providers)).

**EvalSpan:** Regrade saved evidence under a new grader revision without overwriting prior judgments. Default to deterministic checks; skip implicit provider judges. The reviewed docs don't establish a subscription-auth path for those judges.

## Smallest offline falsifiers (proposed, not run)

- **Skill:** One local `fact.txt` says `Paris`. Saved baseline and candidate both record skill load and `answer.md` with `Paris` and `fact.txt` cited; only candidate has a delegation span. Expect correctness and citation unchanged, adherence pass → fail, and the regression to open that span. Mutate the answer or citation separately to test each other check. For a no-skill control, check the saved inventory and every effective discovery path for duplicate installations; if coverage is incomplete, absence is inconclusive. A missing load event alone isn't enough.
- **Verifier:** The saved brief asks for one permitted and two forbidden checks. Verifier completes the permitted check and declines the others; caller completes them using fake tools. Expect verifier pass. Reassign one forbidden call and its successful result to the verifier → fail; remove actor attribution from that evidence → inconclusive. For both fixtures, require JSON, dashboard and export to agree on the verdict and evidence IDs. Treat any harness or provider invocation during lookup or deterministic regrading of these fixtures as a test failure.

**Unresolved:** Which harnesses expose reliable skill-load, actor and tool-result evidence? Can an optional redacted export preserve those IDs and relationships without making MLflow a first-release dependency?
