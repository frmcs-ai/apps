# db/crud/

One subdirectory per trackside service (`pki/`, `kms/`, `vas/`, `tcms/`,
`pis/`, `trackside-warning/`, `advisory-messaging/`, `cctv/`, `ato/`,
`atp/`) holding the generated or hand-written CRUD helpers. Each
package is imported by its corresponding `services/<name>/` binary.
