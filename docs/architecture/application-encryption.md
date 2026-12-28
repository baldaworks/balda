# Application encryption

Balda has one operator-configured root for application-owned at-rest
encryption: `balda.security.key`, overridden only by
`BALDA_SECURITY_KEY`. The value is strict standard base64 encoding of
exactly 32 bytes. Feature-local encryption keys and implicit key generation are
forbidden.

## Ownership and data flow

`internal/apps/balda/secrets` decodes the root once and derives one
AES-256-GCM key per registered scope with HKDF-SHA-256. The derivation salt is
`balda/application-encryption/v1`; scope labels are stable, unique, versioned
compatibility contracts. Trusted composition selects the scope before
persisted input reaches the protector. MCP, Provider, SSH and transport integration packages own their AAD,
schemas, authorization, redaction, and immutable revision policy; the secrets
package owns only derivation and versioned AEAD framing.

New writes use:

```text
version 2 || 12-byte GCM nonce || ciphertext and authentication tag
```

Version 2 opens only with the selected scoped key and feature AAD. Retained
version-1 frames open with a private legacy AEAD built from the same
`balda.security.key`; consumers cannot request it for new writes. Wrong roots,
scopes, AAD, unknown versions, truncated frames, and authentication failures
return the same bounded unavailable result and never partial plaintext.

The registered scopes and persistence owners are checked in
`internal/apps/balda/secrets/testdata/encryption-inventory.tsv`. The companion
exclusions file classifies hashing, random tokens, signing, TLS, password
hashing, and provider-owned stores that are not Balda at-rest encryption.

## Startup, backup, and rollback

Normal startup and maintenance preflight derive the same protectors and
passively open all retained encrypted MCP revisions, OAuth grants, and managed
Provider revisions, including historical and deleted rows. The integration
credential check also opens every retained transport credential before recovery,
including disabled connections. The scope is `balda/integration/credential/v1`.
The AAD is a JSON array of the immutable integration ID and credential purpose.
The backup includes the integration records, ciphertext, import origins and
completion marker together with the same application key. Validation does not
rewrite ciphertext. An empty root remains valid only when no protected state or
write requires it.

The database and exact application key form one backup unit. Stop writers and
take a consistent database backup before moving the identical legacy MCP key to
`balda.security.key`. Retained v1 rows require no rewrite; ordinary new revisions
and grant updates write v2. Once any v2 payload exists, rollback to a v1-only
binary is unsupported. Restore the matching pre-upgrade database and key while
Balda is stopped instead of rolling back only the binary.

## SSH connection keys

The `sshconnections` package owns endpoint validation, key rotation and the
public connection projection. Storage implements its transactional port,
including audit and optimistic version checks on both database engines.
Composition supplies the `balda/ssh-connection/key/v1` protector. The AAD is
a JSON array of connection ID, key version, host, port, SSH username and
pinned SHA256 host fingerprint. Changing a destination requires a new ID
and a newly supplied private key. A rename leaves the ciphertext unchanged.
Rotating the private key increments its generation and takes effect at the
next authentication. Revoke compromised credentials on the SSH server.

Startup and preflight authenticate and parse stored private keys locally,
without opening a network connection. A missing or wrong root prevents
startup while any SSH key remains. Deletion discards the encrypted key
and permanently retires its ID. Include the SSH table in the database backup.
For rollback, stop writers and restore the pre-upgrade database, matching
application key and binaries together. Changes since the snapshot will be
lost. Restored credentials might already be revoked at the SSH server.

Provider revisions reference an SSH connection by ID. They carry no key
or endpoint copy. Provider changes and connection deletion serialize in SQL
across Core instances. Current references, including disabled providers,
active session bindings and both sides of pending runtime operations block
deletion. An unbound historical revision alone does not block deletion.

Within a Core process, acquiring access also holds the connection until its
release. The store holds no SQL transaction or mutex over network I/O.
For every login `sshconnections` authenticates the current key against its
endpoint, parses a signer and clears the decrypted key buffer before giving
the signer to the SSH transport. Login checks and directory probes release
access on return. An ACP stream holds access until its owner calls Close.
The transport reports fixed public errors for a host key mismatch, rejected
login and unavailable connection. It discards remote diagnostics.

If rolling back to a binary without SSH support, stop assigning remote providers
first and restore a consistent pre-SSH snapshot with its application key.

## Adding a scope

A contributor adding Balda-owned encrypted state must:

1. add one stable versioned label to the central scope registry;
2. add a known-answer derivation vector and cross-scope/AAD/root failure tests;
3. inject only the scoped protector at the feature boundary and keep root
   material in composition;
4. preserve bounded plaintext clearing, write-only projections, and
   feature-owned AAD;
5. add exactly one inventory row and classify any new cryptographic imports;
6. add retained-state startup/preflight and SQLite/PostgreSQL restart evidence;
7. update backup, compatibility, and rollback documentation.

Repository gates reject unregistered scopes, encryption consumers, primitive
owners, root constructors, root-like config fields, and feature-specific root
environment variables. Do not add another config key for a new scope.
