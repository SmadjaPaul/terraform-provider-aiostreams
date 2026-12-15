# Onboarding journey of a non-admin account

PLT-901 asks for the end-to-end journey of a non-admin household member, from
the login to the playback on the television, with a synthetic account. The
journey lives in `internal/journey` and reports one PASS or FAIL per step.

## Rules

- The journey never uses a real account: it creates a synthetic account with
  a synthetic password and a synthetic family document.
- The provider never calls `DELETE`: the synthetic account stays on the
  instance that ran the journey. The instance must be disposable, or the
  account must be removed natively with the synthetic password.

## Steps and results

| Step | What it proves | Offline proof (CI) | Live run (tunnel) |
| --- | --- | --- | --- |
| `onboarding/account` | the synthetic account is created | PASS | NOT_TESTED |
| `onboarding/login` | the login returns the document and refuses a wrong password | PASS | NOT_TESTED |
| `profiles/family-picker` | the picker offers the primary profile and the visible non-admin persona, whose clear PIN never comes back | PASS | NOT_TESTED |
| `playback/television` | the playback entry point answers for the family credentials and returns the result contract | PASS | NOT_TESTED |

The offline proof runs against a fake AIOStreams instance in the CI. The live
run needs a disposable instance reached through the tunnel and a synthetic
account, so it is opt-in. A report holds a step name, a status and a detail;
no secret enters it.

## Commands

```shell
go test ./internal/provider/ -run TestOnboardingJourney -v
TF_ACC=1 AIOSTREAMS_ACC_ENDPOINT=https://<tunnel> AIOSTREAMS_ACC_PASSWORD=<synthetic> go test ./internal/provider/ -run TestAccAIOStreamsOnboardingJourney -v
```

The physical playback on a television and the tunnel path need the instance, the tunnel and a licensed title.
