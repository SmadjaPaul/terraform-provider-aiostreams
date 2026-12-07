# PRD-175 — Where the UserData ownership policy belongs

Study on `terraform-provider-aiostreams` at `ceea05b` (`main`), 2026-12-06.
No schema, state or runtime change: a trace, a count and an offline proof. The
step-by-step trace is in the pull request; this page holds the conclusions.

## 1. Three views of one document

| Consumer | Symbols | Needs |
| --- | --- | --- |
| Merge (write view) | `desiredDocumentForUpdate` (document.go:21) | the declared fields and the identity of the list entries; the unknown remote fields must survive |
| Concurrent change (read view) | `concurrentChangeDetected` (configuration.go:423) → `managedFingerprintForConfig` (453) → `managedProjection` (508) | a projection of the remote document that ignores the unmanaged parts |
| Verification after PUT (read view) | configuration.go:296 → `managedFingerprintForConfig` (453) | the same projection, on the document sent and on the document read back |

The write view works on the declared fields and cannot enumerate the fields it
does not know; the read views must ignore what they do not own.

## 2. The two traced cases

| Stage | Case A: a list entry with an unknown remote field | Case B: an unchanged configuration with an unknown planned value |
| --- | --- | --- |
| Plan | `ModifyPlan` (configuration.go:309) → `plannedManagedFingerprint` (349) → `configurationUnchanged` (368) → `desiredDocumentForUpdate(config, nil, &state)` (document.go:21) → the catalog writer (document.go:152-190) → `findObjectByStringPair` (500) → `cloneObject` (458) → `mergeObject` (443) → `redactedDocument` (390) → `redactSecrets` (530); the plan keeps the fingerprint of the state (335) | the same path, but the write-only overlay is merged (document.go:58-64): the document of the configuration holds the key `apiKey` and the document of the state holds none, `redactSecrets` (530) redacts the value but keeps the key, the documents differ, `configurationUnchanged` returns false and the plan publishes an unknown fingerprint (332). The write-only service credentials behave the other way round: `secretKey("credentials")` (558) redacts the whole object on both sides and the plan keeps the fingerprint of the state |
| Merge | `Update` (254) → GET (269) → `concurrentChangeDetected` (423) → `managedFingerprintForConfig(remote, state)` (453) → `managedProjection` (508), which keeps `catalogModifications` with its whole subtree → sha256 (471-501); the writer finds the remote entry by `id` + `type`, clones it and overlays the declared attributes: `shuffle` survives, `name` is replaced | identical: the write view does not depend on the planned fingerprint |
| After the PUT | PUT (client.go:212), GET (287), verification of `managedFingerprintForConfig(desired, config)` against `managedFingerprintForConfig(verified, config)` (296), state published (300-302) | identical; the apply publishes the fingerprint it computes (301) |

## 3. Where the same field property is really restated

| Property | Expressed in | Shared? |
| --- | --- | --- |
| Top-level key owned by the provider | `managedKeys` (configuration.go:509) and the writers of `desiredDocumentForUpdate` (document.go:47-275) | no: two lists, one per view |
| Top-level key owned by the configuration | the extra keys of `managedFingerprintForConfig` (configuration.go:453-468) | data driven, not a list |
| Secret-shaped key | `secretKey` (configuration.go:558), used by `objectString` (document.go:407) and `redactSecrets` (configuration.go:530) | yes, one predicate |
| Identity of a list entry | `findObjectByString` (483), `findObjectByStringPair` (500) | write view only |
| Field injected by the API | the deleted keys of `managedFingerprintWithExtraKeys` (configuration.go:489) | read view only |

Only the first row is a real coupling: a new collection must be added to the
writers *and* to `managedKeys`, otherwise the fingerprint ignores it.

## 4. Count for a comparable field, and the alternative module

| # | Place | What |
| --- | --- | --- |
| 1 | configuration.go:117 `Schema` | the attribute and its nested attributes |
| 2 | configuration.go:34 `configurationModel` and the nested model | the model of the attribute |
| 3 | document.go:152 the writer | the identity, the merge of the unknown fields, the removal of the absent entries |
| 4 | configuration.go:509 `managedKeys` | the top-level key of the projection |

Nothing else: the plan compares the documents built from the configuration, the
drift detection and the verification call `managedFingerprintForConfig`; the
documentation page and the example come with them (`docs_coverage_test.go`).

A module carrying the property and the projection would turn the four places
into one table, but the table would carry, per collection: the top-level key,
the identity keys, the merge rule of the unknown fields, the write-only rule,
the "declared → rebuild, absent → leave alone" rule and the granularity of the
projection. The only projection that could serve both views at once is the leaf
level, and it changes every fingerprint: a state change.

## 5. Responsibilities that stay framework-side or client-side

- Framework: the write-only attributes are nullified in the state before it
  reaches Terraform core (`terraform-plugin-framework@v1.17.0`,
  `internal/fwserver/write_only_nullification.go`); the plan consistency.
- HTTP client (`internal/aiostreams/client.go`): the transport, the basic
  authentication, the operator session, the suppression of the body in the
  errors (`HTTPError`, client.go:86) and the validation of the payload. It
  never interprets the document: it does not know which fields the provider
  owns, so the ownership property cannot live there.
- Provider: the ownership property itself, because only the provider knows the
  schema of the configuration and the fields it declares.

## 6. Offline verification

Already proven: the merge keeps the unknown fields (`document_test.go`,
`merge_test.go`), the concurrency detection (`TestConcurrentChangeDetected`),
the prediction of the fingerprint (`TestModifyPlan…`), the write-only values
(`TestPinBootstrap…`) and the contract fixture (`TestUserDataV237ContractFixture`).

Proven by this study, in `internal/provider/ownership_test.go`:

| Guarantee | Test |
| --- | --- |
| no document sent after a detected concurrent change | `TestUpdateSendsNoDocumentAfterADetectedConcurrentChange` |
| no state advance after a divergent re-read | `TestUpdateDoesNotAdvanceTheStateAfterADivergentReRead` |
| the unknown fields are in the document sent, not only in the document read | `TestUpdateKeepsTheUnmanagedFieldsInTheDocumentItSends` |
| the write-only value is sent, the published fingerprint does not depend on it, no diagnostic exposes it, even on a path that fails | `TestUpdateSendsTheWriteOnlySecretAndKeepsItOutOfTheFingerprint` |
| the granularity of the projection | `TestManagedFingerprintIncludesTheUnmanagedFieldsOfAManagedList` |

Each test was checked against a deliberate break of the guarantee it proves:
the guard of the concurrent change, the verification after the PUT, the merge
of the unknown fields, the redaction of the secrets, the projection.

The diagnostic of the write-only value is checked on two paths that really
fail: the divergent re-read, whose document carries the value, and the answer
of the API that rejects the document and echoes it back.

## 7. Recommendation

Keep the current decomposition. The three consumers need three different
views, and the only property really restated is the list of the owned
top-level keys, restated in two places that must agree. The extraction is not
justified: the table it would replace must carry the whole per-collection
semantics, and a projection that could unify the views changes the state.

Two follow-ups, outside this study: guard the coupling between the writers and
the projection with a test that derives the top-level keys written by
`desiredDocumentForUpdate` and asserts that each of them belongs to
`managedProjection`, the JSON overlay keys excepted; and keep the divergence
of granularity documented, because the merge treats the unknown field of a
managed list entry as unmanaged while the projection treats it as managed.

If an extraction is ever justified, its scope is `internal/provider/ownership.go`
holding the owned top-level keys and their projection rule, without touching
the writers, the client or the schema; the non-regression criterion is that
the fingerprint of `testdata/userdata-v2.37.0.json` stays
`cc6d3ca33d682b98ad067f7ac6e4082244d0f3e7d910ccc870332151afd0d0f7`.
