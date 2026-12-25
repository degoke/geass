# API stability

Programs outside this repository use `/api/v1` through the Go and TypeScript SDKs. This page says what they can count on,
and how the repository holds to it.

## The promise

| Version | What can change |
| --- | --- |
| A patch release, `0.2.0` to `0.2.1` | Nothing breaks. |
| Before 1.0, a minor release, `0.2` to `0.3` | A break is possible. `CHANGELOG.md` says what breaks and what to do. |
| After 1.0, a minor release | Nothing breaks. |
| After 1.0, a major release | A break is possible, with the same notice. |

These changes are not breaks, and can come in any release:

- A new operation, a new optional field of a request, and a new field of an answer.
- A new value of a field that names a state, such as `state`.
- The text of an error message. The `code` of an error is part of the promise.

These changes are breaks:

- To remove or rename an operation, a field, or a query parameter, or to change its type.
- To make a field of a request required, or to take fewer values.
- To leave out a field of an answer that was always sent, or to change the status of a success.
- To ask for a different scope.

Only the operations in `api/openapi/v1.json` have the promise. The other routes under `/api` belong to the dashboard.

## How it is held

1. **Each operation has a contract** in `internal/dashboard/api_v1_contract.go`: its scope and the type of its answer.
   The types are in `api_v1_replies.go`. An answer is rebuilt from its type, so a field that no type names is never sent.
   In the tests, an answer that does not fit its type is a failure.
2. **`api/openapi/v1.json` is the description of the API.** `make api-docs` writes it, and the generated part of both
   SDKs. A test fails when the file is not current.
3. **`make api-compat` compares the description with the last release**, the one in `hack/crd-baseline-ref`. CI runs it.

## Add or change an operation

1. Add the operation to `v1Operations`, and its contract to `v1Contracts`. An operation without a scope refuses every
   scoped token.
2. Give it a name in the SDKs, in `hack/gensdk/calls.go`.
3. Run `make api-docs api-compat`, and commit the files.

To replace a field, add the new one beside the old one, and keep both. If a release can break the API and must, list the
break in `hack/api-compat-exceptions.yaml` with the reason, and tell people in `CHANGELOG.md`.
