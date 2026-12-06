# RQ-2: Independent transport evidence after Lab 07.1

Status: implementation under review. This is not representative qualification.

The Lab 07.1 aggregate mismatches (87 vs 58 and 229 vs 225 client
attempts/server requests) occurred during severe generator degradation.
Client timeouts do not establish whether the independent server received
the request. A server entry does not establish that the client parsed a
complete response. #255 repairs the incomplete response phase accounting
when the first byte is observed but Client.Do fails before returning an
HTTP response.

## Aggregate crosscheck

The offline access-log auditor now distinguishes known client response
statuses from transport attempts without a known status and transparent
transport retries. Where available, transport-attempt counts bound the
population rather than counting local request construction failures as
server traffic. Historical reports lacking usable trace counts retain a
conservative completed-plus-cancelled upper bound.

Unresolved attempts or retries widen the possible count envelope, but
a count inside that envelope is NOT_ASSESSABLE, not a verified MATCH.
A contradiction outside the envelope remains MISMATCH. HTTP p95 is not
compared if the server/client response counts differ or the transport
population is unresolved. Equal aggregate counts, even without detected
transport uncertainty, establish only aggregate agreement, not individual
identity or a causal diagnosis.

## Independent per-request control

A deterministic loopback control sends four opaque synthetic request
identities. The server independently records each receipt and its selected
response behavior before writing a response:

| Control | Server receipt | Client complete HTTP response | Native outcome |
| --- | --- | --- | --- |
| Normal HTTP 200 | Yes | Yes | Success |
| HTTP 503 | Yes | Yes | Failure |
| Connection closes after partial headers | Yes | No | Failure, incomplete response phase |
| Injected pre-transmission timeout | No | No | Failure, no first byte |

The test compares each identity, not just aggregate counts. It does not
add identifiers to production requests, store real session data, or
change the scheduler, client timeout, SLOs or safety envelope. The
transport-level timeout injection is not a measurement of WAN behavior.

Unit regressions also replay the two observed Lab 07.1 aggregate count
patterns, including cancellation, retries and surplus/deficit controls.
The actual individual request IDs from that historical lab were not
collected; its discrepancies cannot retrospectively be resolved by
this control. A future LAN qualification needs independently correlated
IDs and explicit server receive/respond events before treating
ambiguous timeouts as reconciled. Full CI and field validation pending.

## Subsequent regression implementation

PR #258 is integrated in master `1352edc88af8e02b2216c57fe3a396399640ac2f` and adds concurrent tests using an independent server ledger. Lab 08 reconciled 35/35 individual transport experiments, including 15 incomplete response phases. These observations do not retroactively reconcile Lab 07.1 discrepancies or close the remaining concurrent field matrix. RQ-5 native capacity replay conservatively withholds positive support when transport failures or transparent retries remain unresolved.
