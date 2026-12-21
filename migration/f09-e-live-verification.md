# F09-E live subscription interoperability verification

Status: **Isolated interoperability passed; production acceptance pending**. Separate Owner approval is required for deployment and state-changing tests. Synthetic integration tests have passed. This procedure does not authorize deployment, production changes, issuance, renewal, or revocation.

## Preparation

Use an Owner-approved staging 3x-UI panel and a dedicated authorized test customer. Record the panel ID, test order reference and test window without recording credentials. Obtain explicit approval for any state-changing test, including issuance, renewal or revocation. Use a test wallet and agreed spending limit. Keep production panels untouched.

Confirm the panel version supports the existing client API, the subscription service is enabled, and the public subscription URL matches the exact HTTPS origin and path exposed to customer devices. Check the panel's subscription settings and any reverse-proxy configuration. The management URL and VPN host do not establish this URL. Confirm TLS certificate validity and customer-network reachability. Never paste a full per-client subscription URL into a ticket or terminal.

## Configure

For the approved test instance, set HCM_XUI_SUBSCRIPTION_BASES in its protected process environment. Supply a JSON object keyed by HCM panel ID, with the exact public HTTPS subscription base ending in a slash. Example format only, using a reserved example domain

    {"7":"https://subscriptions.example.test/custom-path/"}

Use the verified values for each panel. Do not include client IDs, tokens, credentials, query parameters or fragments. Keep panel mappings under the same configuration access controls as other service settings. The service must receive the environment at startup. Any restart or deployment requires separate Owner approval. The configured host must satisfy the existing panel DNS/IP restrictions. Redirects are rejected.

## Read-only checks

1. Sign in with an authorized account and open an existing test client's protected details. Confirm Direct VPN Key and Subscription Link are separately available. Use Copy and QR only after re-authentication. Check an unauthorized account cannot retrieve either credential.
2. On a trusted test device, import the direct key and subscription separately. Verify both resolve to the same client identity, inbound, quota, validity and device limit. Connect using each import under the approved test conditions. Check the subscription endpoint returns the same direct configuration. Compare locally without recording the values.
3. Capture aggregate traffic counters before and after imports and connections. An import may only fetch configuration; actual connections and background traffic can increase counters. Record the test window and expected deltas, allowing for counter refresh delay and unrelated traffic. Do not require unchanged traffic counters.
4. Repeat for each approved panel. Check a missing or incorrect base, unreachable endpoint and mismatched subscription remain Unavailable with Copy/QR disabled. Verify the direct key remains usable. Do not change live panel settings to simulate failures.
5. Record aggregate counts before and after read-only actions: remote clients, wallet ledger entries/balance and capacity reservations. Repeated lookups and QR requests must leave these unchanged. Check audit entries contain action and actor only, without credential contents.


## Authorized mutation checks

Perform only with explicit approval in the test environment.

1. Issue one new test key in the selected group. Verify exactly one remote client, one reservation lifecycle and the expected wallet settlement (or no debit for a free key). Repeated confirmation must return the same operation without another charge or client. Verify both imports.
2. Renew the same client using the approved preview and confirmation. Confirm the client identity and subscription ID stay the same, the resulting quota and expiry match the confirmed terms, and existing usage follows the configured renewal policy. For a free renewal, verify no wallet debit. For a wallet-charged renewal, verify exactly one authorized debit for the confirmed amount. Neither case creates a new client or allocation reservation. Record the operation and ledger references without credentials.
3. Re-import or refresh the subscription and check the updated terms. Test revocation using the approved test-client control. Confirm the panel's disabled/deleted state and that direct access and subscription behavior match the panel's documented policy. Do not assume a cached subscription disappears immediately. Revoking auto-renewal consent alone must not revoke VPN access or charge the wallet.
4. Reconcile ledger, reservation and remote client counts with the recorded operations. Stop on uncertain remote outcomes and use the existing reconciliation workflow. Do not retry a mutation blindly.

## Troubleshooting

- Unavailable immediately — check the panel ID mapping, environment loaded by the running process, trailing slash, HTTPS, and subscription service enablement.
- TLS or connection failure — check public DNS, certificate chain, reverse-proxy routing and the existing IP policy. Do not disable TLS or bypass IP restrictions.
- Redirect — configure the final verified public base. The verifier will not follow redirects.
- URI formatting difference — a remark, encoding or equivalent serialization may differ while the client identity and effective connection settings remain the same. Compare decoded values locally without recording credentials. The current verifier requires one exact direct URI after plain-text/base64 decoding, so even a harmless formatting difference can report Unavailable. Record a formatting mismatch and investigate compatibility without bypassing verification.
- Identity or configuration mismatch — a different UUID, subscription ID, inbound, host, transport/security parameters, quota or expiry requires investigation. Stop and reconcile the selected panel and confirmed operation; do not treat the result as a formatting issue.
- Legacy record unavailable — confirm the saved client identity and inbound can be verified on the panel. Do not manufacture a subscription ID or URL.
- Renewal mismatch — compare the confirmed operation with the panel's current quota and expiry. Stop and reconcile uncertain outcomes.

## Per-panel acceptance record

Complete one row per required panel. Use panel IDs and redacted operation references only. Record Not tested, Pass or Fail for each check; add rows as needed.

| Panel ID | HTTPS base / TLS | Direct + subscription import | Renewal / quota / expiry | Revocation | Ledger / reservations / clients | Date / reviewer |
| --- | --- | --- | --- | --- | --- | --- |
| Pending | Not tested | Not tested | Not tested | Not tested | Not tested | — |

Record free and charged renewal results separately in the panel evidence, including expected and actual debit counts and traffic deltas.

## Evidence and closure

Record only timestamp, panel ID, test operation reference, pass/fail, redacted status and before/after counts. Keep credentials, subscription IDs, QR images, authorization headers and full URLs out of logs, screenshots, shell history, tickets and test reports. Check proxy/access-log redaction before testing. Clear test clipboard and close credential dialogs after use.

If verification fails, stop testing, retain sanitized evidence and restore the prior test-instance configuration only with approval. Do not delete clients or reverse charges manually. F09-E remains pending until the Owner reviews successful live results for every required panel. No production changes, deployment or checkpoint are authorized by this runbook.

## VPS availability check — 2026-12-18

Pinned SSH access to the Phase E VPS succeeded. Read-only checks found no running x-ui, 3x-ui, Xray or HCM service, matching containers, known panel/subscription listener ports, or isolated HCM test directories. No appropriate test panel was verified. No service, OS, production data or panel configuration was changed. Live interoperability checks remain unperformed.

## Isolated live test — 2026-12-18

Owner approved the isolated installation. Official 3x-UI v3.12.0 archive checksum was verified before execution. The lab uses private network namespaces, a lab CA and a dedicated VLESS inbound. No public ingress or production deployment was added.

- One synthetic client was created by the HCM provisioning path. HCM did not mark the order completed because verification failed. No second client was created during subsequent read-only checks.
- Real 3x-UI returns HTTP 200 with success=false for a missing client. The current HCM creation path expects 404. A lab-only candidate checked the authenticated full client list before classifying absence.
- The inbound needed its custom share address set to the configured VPN hostname. Direct and subscription URIs then represented the same client. Their display fragments differed, so byte-for-byte comparison rejected the subscription. A lab-only candidate compared parsed connection fields while ignoring the display fragment. Read-only HCM verification passed with that candidate.
- Both direct and subscription imports carried real HTTP traffic through the same isolated VLESS client to a lab-only endpoint. No credentials were included in the evidence.
- The attempted remote renewal update was rejected. An unchanged-state update was also rejected. The client remained enabled with its original quota. Renewal, revocation, wallet settlement and durable reservation reconciliation remain unverified. Stop further mutations until the update contract is resolved.
- The lab-only candidate has not been applied to repository source. It needs regression coverage and review before adoption. Public DNS, public TLS and customer-network reachability remain separate gates.

Resource monitoring recorded 206 samples, 1,095–1,245 MiB available RAM and 11,136–11,191 MiB free disk. No abort threshold was reached. The lab occupied approximately 449 MiB. The protected host listeners remained present. The panel service used about 64 MiB RAM at the final check. The temporary echo service and monitor were stopped; the isolated panel and its data remain for Owner review. No production service or customer data was modified.

F09-E remains pending. Removal of the isolated panel requires Owner approval.

## F09-E interoperability remediation — 2026-12-18

The isolated 3x-UI v3.12.0 lab remains running for Owner review. Schema v27 and production services were unchanged.

### Root cause and repository changes

- Missing clients return HTTP 200 with success=false on this version. HCM now requires an authenticated, complete client-list read and an unambiguous absence before creating. Failed or ambiguous reads remain uncertain. Reconciliation never creates a client.
- Direct and subscription links differed in display fragments. The verifier now compares parsed VLESS parameters or decoded VMess configuration, ignoring only the display name. Different identities, endpoints or security parameters remain rejected.
- The renewal request sent back a client record containing allowedIPs as a string. The v3.12.0 update handler expects an array, and rejected the request before applying changes. The version-matched update service preserves omitted fields. HCM now sends the explicit mutable fields as a flat JSON body and verifies the same client and resulting terms by readback. The same fix applies to protected client updates.
- Official tagged source: https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/service/client_partial_update.go and https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/controller/client.go.

### Isolated evidence

- The original uncertain synthetic operation was investigated using its deterministic client identity and panel readback before further issuance. The earlier temporary HCM database was not retained, so its original wallet settlement cannot be reconstructed from a durable local ledger. No blind retry was performed.
- A distinct paid operation passed direct/subscription verification and repeated confirmation without additional ledger or reservation records. Its synthetic wallet decreased from 6,000 to 3,000 MMK.
- A charged renewal passed same-client readback and subscription resolution. The synthetic wallet decreased once from 3,000 to 0 MMK. The renewal completed without creating a replacement client.
- A distinct free issuance passed subscription verification with zero wallet charge. A protected client update disabled that same client and readback confirmed the disabled state.
- Existing and legacy subscription lookup passed. The earlier isolated transport test passed direct and subscription imports through the same VLESS identity. These checks used a private lab CA and private network namespaces.
- The lab test exposed a separate existing limitation: a custom group plan without a source plan can fail renewal insertion because key_renewals.plan_id is required. The live renewal used an existing source-backed plan. Investigate this separately before claiming custom-plan renewal support.
- Resource monitoring retained 212 samples at review, with 1,095–1,245 MiB available RAM and 11,079–11,191 MiB free disk. Protected listeners remained present. The temporary monitor stopped; the isolated panel was retained.

### Remaining gates

Public DNS, public TLS and customer-network reachability remain unverified for production panels. Verify each required panel separately with Owner approval. The original temporary operation's financial reconciliation remains a limitation. No production deployment, panel removal, commit or push was performed.

## Final verification — 2026-12-19

- Corrected two allocation fixtures to migrate through schema v27, and the Telegram group-issue fixture to the same schema. Updated the panel-client test mock to accept the v3.12 flat update body. All existing permission, balance, capacity and conflict assertions remain in place.
- Full Go suite with both synthetic fixture sets enabled: **176 top-level passed, 0 failed, 0 skipped**. Including subtests: **234 passed, 0 failed, 0 skipped**. Go vet passed.
- Previous full runs exposed two schema-fixture failures, then two further fixture/mock failures. All four targeted tests passed after correction.
- All 119 non-test Go source files matched the source used for the passing isolated live tests. Only test files changed in this final verification. The lab database remained at v27, with two completed provisioning operations, two reservations and one completed renewal. The paid issuance and renewal each debited 3,000 MMK; the free issuance had no debit. The isolated panel remains running.
- The existing custom group-plan renewal limitation and the original temporary operation's missing durable ledger remain open as described above. No additional live mutations were performed during this final test run.

### Separate production acceptance gate

Production public HTTPS verification requires explicit Owner approval for each panel. Verify public DNS, trusted TLS, configured panel-specific subscription base and customer-network reachability. Then, using a dedicated authorized test client, verify direct and subscription imports, renewal, expiry, revocation and ledger/reservation counts under the approved test scope. Record only redacted references and results per panel. No production configuration or deployment is authorized by the isolated test results.
