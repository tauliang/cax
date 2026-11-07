# Implementation decisions

These decisions are recorded in chronological order from the implementation ledger. The user clarified delivery as one commit per story: 15 story commits. The additional user-authored commit `8f2fdfa` is preserved, so the delivered history includes that commit as well. Entry 2 below is superseded by this clarification.

## 1

> Ruling: User named feat/enrichment, overriding the plan’s suggested codex branch. Work in this checkout to preserve existing development setup; no main changes. Cost if wrong: branch/workspace relocation only.

Cost or rework if wrong: Moving the feature work to another checkout would require preserving its local setup and uncommitted work.

## 2

> Ruling: User requests one remote commit. Keep local story commits for recovery and squash all delivered changes to one commit before push. Cost if wrong: history can be split from local backup.

Cost or rework if wrong: This initial consolidation decision was superseded by the user’s explicit choice of one commit per story. No consolidated delivery is authorized; history rework can use the local backups.

## 3

> Ruling: User approved the whole plan via “Go”, including the proposed four-service/five-bundle matrix and inline/local-only reviewer approach. No repeated design approval. Cost if wrong: editable catalog/config changes can be reviewed and revised.

Cost or rework if wrong: The service/persona catalog and signed configuration would need revision.

## 4

> Ruling: Real/manual/private/hosted gates require actual evidence and remain pending; implement all code/tests independently and request necessary user participation when runnable. No false completion. Cost if wrong: final release remains gated instead of claiming unsupported acceptance.

Cost or rework if wrong: Release remains pending until the external evidence is supplied; further acceptance work is required.

## 5

> Ruling: T01/T02/T03 share the new signed manifest envelope. T01 owns reviewer-origin optional capability foundation, T02 extends catalog, T03 action assurance. Feature-specific tests may start independently but edits are serialized. Cost if wrong: compatibility migration rework.

Cost or rework if wrong: A mistaken shared envelope would require compatibility and migration rework.

## 6

> T06 read-only preparation by timed_grant_migration_notes identified legacy nullableexpiry, unversionedSetGrant/operator/democtl, approvalclearsexpiry, Enrollfinitepath and Inspectversionhandoff; no files/runtime changed. Ruling: legacyNULLexpiry cap deterministic updated_at+24h once, notmigration/startuptime; preservefixedexpiry/terminalstates. Why: boundsunlimitedlegacywithoutrestart renewal; costearlyexpiry/newapproval documented. Exacthandoffbrief6.

Cost or rework if wrong: A legacy grant can expire earlier than an unlimited grant did, requiring a new agency approval. The cap is anchored to its original update and never renewed at restart.

## 7

> T08 completionnetwork Ruling: single-usepubliccallback/providerexchange plusboundedidentical authenticatedRESULT retrieval endpoint forsamecaller/flow/browser/context/action/consent/originalintent, original<=5min/supportingexpiry/cap10000/no extension. PortalstoresONLYopaqueGWcompletioncode/receipt, NEVERupstreamOAuthcode/token/proof. Precompletioncancelkeepsvalidoldcontext. AFTERGWreplacecommit oldauthorityNOTclaimedvalidonunknownnetwork/cancel; explicitretryrebindorsigninrecovery whileprivateblocked, no oldprivate-restoration. CASrejectwithdraw/logoutandretireabandonedreplacement. Why: preventlostresponseorproviderduplicatewhilepreservingcontrolledrecovery; costadditionalboundedcompletionstate/explicitUIrecovery. Workerimplementingnegatives/interfaceTDD; noT08report/commit/DONEyet.

Cost or rework if wrong: Continuation and recovery would need rework within the original authorization and expiry bounds.

## 8

> T10capacity/SQL Ruling: DBrequest/granttriggers+atomicfanoutwithcapacityadvisorylockFIRSTatStoreTXentrance(beforeactor/key/account) accepted DEMOserializationtradeoff; allwritersincldirectSQL/migrationsmustavoidrow->capacityinverse(e.g.BEFORESTATEMENTlock/proof). ReadsoutsideTXunaffected; T15measureactualperformance,no budgetwaiver. Rollbackaudit/outbox/businessallnone; overflowretryableUnavailable/no speculativecommittedstate. RootflagcomputedfutureStarts scheduled->active maynotchangegrantrow: explicitpersist/materialize relevanttimeactivation/audit/eventONCE, triggersaloneinsufficient. CapabilityAUTOsyntheticfinebutexplicitv5optinmustworkreal/ordinaryLoginGov/idmeprotocolswithsyntheticagencies (notupstreamfeed), notpermanentsyntheticCSPrestriction. Workercontracts/privacy/atomicTDDmoving, eventgenerated+pinnedvalidationGREEN, missingSubscriptionsPostgresRED. NoT10commit/report/DONEyet.

Cost or rework if wrong: The admission lock trades agency write throughput for bounded atomic fanout; an incorrect lock order would need correction before use.

## 9

> Ruling: keepT15finalstorylocal until BOTH task review and broadwhole-branchreview/finalintegratedverificationareclean, then foldanyintegrationfixesintooneT15commitbeforeFIRSTpush — userrequires15totalstorycommits; prior14remotehistorypreserved/noforcepushneeded. Costifwrong: finalstorypushdelayedwhileproperreviewruns; nofeatureworkpaused. Broadreviewfixesmustbeexplicitlydocumented/tested, nothidden.

Cost or rework if wrong: Review can delay delivery. Prior remote history is preserved, and integration fixes remain in the final story commit before its first push.

## 10

> T13additionalinterfaceRuling: privateadminDSN/keymaterialviaPRIVATEfile/env/ownedPGbootstrap NOTliteralpasswordCLIarg/ps/errors/reports; CLIconfigPATHfine. No rawDSN/token/subject/handles inresultdetails. Actualprovider/profile linkerrequirementreiterated: connectedlocalproviderfixture→productionlogingov/IDmeclientvalidatedIdentity→gateway-ownedagencyassertion→samewirematrix preferred; existingT12localLGbrowser/GW/consent/status/outagecorroborationacceptedonlyexactfrozenruntimehashscope. Workercontinuecore+link, noT13reportcommit yet.

Cost or rework if wrong: Private configuration and the conformance harness would need adjustment; credentials remain outside command-line arguments and published evidence.

## 11

> Ruling: implementactualaggregatefixturecache/call countersratherthanleaveautomatableAC07partial—sourcecriterionrequiresmeasuredcache/events/calls, persisteddecisionscannotinfercachehits/coalescing/attempts—costadditionalGo/runtimeinstrumentationtests+fullsourcegatesandonefreshComposeafterfix. MetricsONLYexplicit-enabledANDsignedlocalfixture/internalmTLSoperatorrole/static≤4publicservicelabels/nocontext-subject-token-accountIDs/nopublic-actual-stagingroute. Countcachefastbranch/misses, singleflightfetchexecutions(orpreciselysharedresultreceiptsnotcallsavoided), statusHTTPattemptsatprePOSTincludingfailedtransport; baseline/endphasecomparisons.

Cost or rework if wrong: The fixture-only metrics interface adds maintenance and verification work. Its counters are restricted to configured public service labels behind operator mTLS.

## 12

> Ruling: closecachedAexpirywhileblockedB/finalreturnconsentexpiryedge—invokealreadychecksreturnfromupstreambutcacheplusblockedotheragencycouldcrossconsentexpirybeforefinalfilter—costfocusedclock-raceregression+currentGo/native/Composeverification. No protectedactionbypassclaimed. WorkercurrentnativefrozenrunFINISHEDthenunfreezedspecificallythese2changes; rootHOLDnewfinalCompose/Python/Go untilworkerrefreeze. Final601srepeatAFTERgates/sourcefreeze, first12000/1200datasetbudgetsvalidbutUTCwall599.996442 limitationnotfulltimingacceptance.

Cost or rework if wrong: A result that crosses its consent/configuration deadline is omitted, and the user may need to reconnect or refresh after valid configuration is restored.

## 13

> Ruling: E13.3.AC06 may be verified for its literal local/conditional scope once the available CAX/agency/browser/log canary and retention checks pass and absent deployed ingress/telemetry remains explicitly pending under its original gates; an explicitly labeled APIRequestContext subset does not mean every possible body was inspected. E13.3.LG03 is a documentary/control criterion and may be verified after final artifact scanning and review confirm human opt-in real-provider scripts, fixture-only load/fault guards and aggregate exports without real identity/provider secrets. Full actual journey and registered-certificate criteria LG01/LG02 remain open. Cost if wrong: acceptance wording must be corrected and further scoped checks performed; no production or actual-account proof may be inferred.

Cost or rework if wrong: Refine the acceptance statement and repeat the missing scoped checks. Live, private deployment and full-retention claims remain gated by their own evidence.

## 14

> Ruling: A valid cached status whose freshness deadline passes while a sibling call is in flight must receive its one bounded refetch under unchanged current consent, session and binding. After all refetches, a final non-I/O sweep must validate every result against its own captured authority/revision and current consent, configuration and result validity. Revisit newly stale siblings while allowing at most one refetch per service under the existing shared three-second composition deadline and four-call concurrency limit. Cost if wrong: additional status calls or omitted results during unresolved churn; repeat the affected privacy/availability tests and measured workload. No stale authority, cache deadline or acceptance threshold is relaxed.

Cost or rework if wrong: More bounded status reads or unavailable results require correction and fresh verification; consent and freshness boundaries remain enforced.

## 15

> Ruling: Unknown reviewer-decision recovery retains the exact serialized payload, expected version and idempotency key only within the active authorized reviewer session. Logout, expiry or reload retires that in-memory retry state; a later sign-in must read the current agency-owned queue and require a new deliberate decision, with no automatic replay. Why: preserve shared-device clearing and the existing session/authority bounds rather than retaining a previous reviewer’s private operation across sessions. Cost if wrong: add agency-owned, authenticated receipt recovery for the same reviewer; until then an uncertain outcome is reconciled from the authoritative agency queue.

Cost or rework if wrong: Add agency-owned receipt recovery bound to an authenticated reviewer. The current UI deliberately clears the prior session’s private retry state and requires authoritative queue rediscovery and a new explicit decision.

## 16

> Ruling: Correct the newly identified reviewer sign-in cookie/identity race before delivery, using a narrowly scoped additional security correction and review after the planned final fix wave. Why: overlapping successful sign-ins can leave the displayed reviewer inconsistent with the browser credential; the user explicitly requested continued implementation, and this load-bearing identity defect must not be parked to satisfy a process cap. Cost if wrong: additional reviewer UI/browser verification and source-provenance updates; no unrelated feature expansion or repeated unaffected backend/workload suites.

Cost or rework if wrong: Additional focused sign-in and cookie-jar verification, plus updated UI/source evidence. Backend and citizen workload results remain under their original measured scope unless their inputs change.

## 17

> Ruling: Complete reviewer cookie/identity protection across tabs by requiring an agency-validated per-session binding on every private reviewer data request, matched to the current cookie; stale tabs must fail closed and clear/reconcile their UI without touching the other session or extending idle validity. Why: a host-wide cookie can change outside one React instance, so same-tab sign-in serialization cannot prevent another reviewer’s data being displayed under an old label. Cost if wrong: authenticated API clients must send the binding, contracts and tests require updates, and the changed agency runtime needs fresh coverage/browser/workload evidence.

Cost or rework if wrong: Tightened reviewer API clients need the documented session binding. Revalidate contract generation, session/role/privacy bounds, two-page cookie behavior and the updated runtime’s measured workload.

## 18

> Ruling: Correct the hosted Linux test-harness portability failure and preserve one commit per story by folding the reviewed correction into only the agent-created final E13.3 commit, with a local backup and an exact lease on remote 84963b5. Why: the user explicitly requested one remote commit per story and continued completion; the first real hosted run revealed a macOS-only temporary-directory assumption. Never rewrite prior story/user commits or a remotely advanced branch. Cost if wrong: consumers who fetched the earlier final-story SHA must resync; the backup and hosted-run record retain that version, and the lease prevents overwriting later remote work.

Cost or rework if wrong: An already fetched final-story SHA changes. Preserve the exact prior commit locally and use a lease tied to that remote SHA; if the remote moved, stop the rewrite and retain the other changes.

## 19

> Ruling: Fix the delivery timer test oracle to use the authoritative PostgreSQL-persisted deadline, with deterministic microsecond-aligned and sub-microsecond clocks, while preserving exact expiry, wake, idle and shutdown assertions and all production timing limits. Why: the hosted Linux run exposed timestamp truncation to microseconds; the application correctly scheduled 59.999999384 seconds, while the test incorrectly required exactly 60 seconds from a nanosecond clock. Cost if wrong: additional clock/persistence boundary tests and another hosted run; no production tolerance is widened. Preserve one story commit by backing up and lease-protecting only our current final commit 836d5b0.

Cost or rework if wrong: Add further persistence/clock boundary cases. The stored deadline remains the exact oracle; runtime deadlines, expiry and no-polling requirements stay unchanged. Back up the prior final-story commit and update only against its exact remote lease.

## 20

> Ruling: Correct only the two Go test files rejected by the hosted formatting gate and preserve one commit per story by folding the reviewed correction into the final E13.3 commit after backup and an exact lease on remote d9b4721. Why: the hosted run passed the prior Go, UI, build, audit, matrix and tooling stages before the formatting failure; the user requested continued completion and one story commit. Cost if wrong: consumers who fetched the prior final-story SHA must resync; preserve that commit and stop if the exact remote lease fails. No production behavior, prior story or user commit is changed.

Cost or rework if wrong: Add the necessary focused verification for any actual behavioral difference. This correction is limited to formatting with identical parsed syntax trees; hosted browser and later workflow stages still require a new run.

## 21

> Ruling: Recheck the current authority-bound cache inside a status singleflight after a captured miss, isolate explicit manual-refresh flights from cache-reusing flights, and order successful cache writes by a saturating process-local fetch sequence. Why: a caller can arrive after an earlier flight completed; a manual refresh must still obtain a fresh agency decision; and separately running flights can finish out of order. Cost if wrong: an ordinary and a manual flight for the same service may each issue a bounded agency call; later-started successful work wins the cache, even if an older response arrives last. Retain existing concurrency and timeout limits, passive session validity, final response sweep and exact metrics.

Cost or rework if wrong: Refine coalescing or sequencing without letting a manual refresh reuse cached data, older work overwrite a later success, or a stale consent, binding or revision restore private state; repeat affected native, race and workload checks for any runtime change. Sequence exhaustion fails closed rather than wrapping.

## 22

> Ruling: Fail dashboard delivery closed if verification completion is unresolved or readiness is lost while a sibling agency request is in flight. Why: a previously cached private tile can otherwise escape the session-wide recovery block when gateway completion has an unknown outcome, even though new private requests are rejected. Preserve the existing 409 recovery response, readiness failure, passive idle behavior, rebind and final authority sweep; do not alter continuation semantics or unrelated endpoints. Cost if wrong: affected dashboards may fail closed until recovery, and the changed runtime requires renewed race, native and workload verification.

Cost or rework if wrong: Refine final delivery and recovery coordination without returning private status during unknown completion; repeat focused authority and runtime evidence.

## 23

> Ruling: Use the current final passive authorization snapshot as the dashboard read decision point, retaining the reviewer's original concern and withdrawal. Why: the specification requires rejecting recovery already established at that decision point, but does not require serializing an already-admitted response's network writes with later recovery or revocation. Cost if wrong: already-admitted overlapping responses may finish delivery after a concurrent authority transition; a stricter future contract needs bounded per-session coordination and tests, without holding the global session-store lock across slow network I/O.

Cost or rework if wrong: Specify and implement stronger response-delivery ordering explicitly, then repeat affected concurrency and runtime verification. This ruling does not waive any fresh protected-operation check or permit a marker committed before the final snapshot to be ignored.

## 24

> Ruling: Correct the timed-grant browser test's ordering assumption with a bounded, fixture-only committed-event acknowledgement and outbox barrier before positive launch confirmations, and retain sanitized stage diagnostics. Why: a controlled original resume event can arrive after an authorized launch response and invalidate its handoff; the precise cause of the hosted failure remains unproved. Keep exactly one deliberate confirmation per launch, all negative suspension, expiry and revocation assertions, security guards, lifetimes and deadlines. Cost if wrong: fixture-only private aggregate observation adds test latency and must fail boundedly on stalled or malformed fixtures; refine the test and repeat its focused browser evidence without weakening protected-operation checks.

Cost or rework if wrong: Improve fixture event attribution or timing diagnostics and repeat the affected synthetic journeys. No replay, event disabling or security-bound relaxation is authorized; the hosted rerun remains open.

## 25

> Ruling: In the synthetic timed-grant journey, schedule review due after the positive activation and post-resume handoffs but before the same 15-second grant expiry, derive the due wait from that single schedule, and explicitly retain the due-review keep check. Why: a controlled native experiment showed an acknowledged scheduled review event can advance the service revision during a successful launch completion and produce 503; the exact cause of hosted run 41423203851 remains unproved. Preserve the three-second activation offset, 15-second grant, 90-second test bound, API deadlines, explicit confirmations, event barriers, fixture checks and all suspension/expiry/revocation denials. Cost if wrong: test time is redistributed inside the same expiry window, and a slow positive phase fails diagnostically rather than passing after a crossed review boundary.

Cost or rework if wrong: Refine the fixture phase ordering and rerun focused synthetic journeys and hosted CI; never weaken authorization, replay protected actions or disable lifecycle events.

## 26

> Ruling: Make the disposable reviewer multi-tab test proxy fail held responses on non-200, transport failure or client abort, bound its waits and shutdown, and close only its own listener and connections after security assertions. Translate an Origin only when it exactly matches the proxy's own origin. Preserve all three real cookie-header order cases, seven stale 401 checks, live 200/204, logout and CSRF checks, and the unchanged 10-per-minute login limit. Why: controlled synthetic failures showed the previous held promise could remain unresolved, and a local run passed the security checks before the old-style proxy shutdown exceeded five seconds; the exact stage of hosted run 41427131920 remains unproved. Cost if wrong: a slow or broken test proxy fails with sanitized stage/status instead of waiting for the 120-second test timeout; refine only the owned test transport without changing production sessions, provider/API bounds or adding retries.

Cost or rework if wrong: Repair and retest the fixture-only proxy and its owned connection cleanup. Do not weaken identity binding, alter the production rate limit or destroy unrelated sockets.
