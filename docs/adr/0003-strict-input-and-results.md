# Input is parsed strictly, and an unknown answer stays unknown

Go's `encoding/json` is lenient in ways that would let a malformed plan, suite or adapter event pass as valid, so `internal/strictjson` walks the tokens first.

- Field names must match exactly; `encoding/json` would accept case variants. Pointers in input types detect omission, not permission for `null`. Saved records have no `omitempty`: a missing required key isn't the same as a saved `null`.
- `null` is refused for non-nullable values, because `encoding/json` silently leaves primitives unchanged on `null`.
- Unpaired UTF-16 escapes are rejected before `encoding/json` replaces them with U+FFFD. Escaped backslashes are skipped, so regex escape sequences pass through.
- Inside `json.RawMessage`, nested checks are skipped so the eventual consumer gets the original value. Recognised but unsupported suite fields are `json.RawMessage`, so explicit `null` is refused by field name while omission stays nil.
- Once a message that could have been the final answer lacks an agent, finality or text, the answer is unknown for the rest of the attempt; a later message can't resolve the ambiguity. When reports name conflicting models, the model is cleared and the attempt is an adapter error.
- The JSON envelope's `ok` reports whether the command succeeded, not whether checks passed. Error envelopes carry a stable code for scripts and a message naming the offending path, setting, field or value. Messages never include adapter stderr, unrelated environment values or file contents.
