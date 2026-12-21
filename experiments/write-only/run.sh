#!/usr/bin/env bash
# Write-only version placement: one root wo_version on a PUT resource, and a
# <attr>_wo_version next to each secret holder on a PATCH resource. A fake API
# logs every request body to $WO_API_DIR/log.jsonl.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${DEV_3X_TFRC:?run experiments/run.sh, or export DEV_3X_TFRC to a dev_overrides CLI config}"
export CHECKPOINT_DISABLE=1
export TF_CLI_CONFIG_FILE="$DEV_3X_TFRC"
WO_API_DIR="$(mktemp -d)"
export WO_API_DIR

pass=0
fail=0
check() {
  local label="$1" expected="$2" actual="$3"
  if [ "$actual" = "$expected" ]; then
    printf 'PASS  %s\n' "$label"; pass=$((pass + 1))
  else
    printf 'FAIL  %s\n      expected: %s\n      actual:   %s\n' "$label" "$expected" "$actual"; fail=$((fail + 1))
  fi
}
check_match() {
  local label="$1" pattern="$2" out="$3"
  # Terraform wraps long diagnostics, so match on the output as one line.
  if printf '%s' "$out" | tr -s ' \n' '  ' | grep -qE "$pattern"; then
    printf 'PASS  %s\n' "$label"; pass=$((pass + 1))
  else
    printf 'FAIL  %s\n' "$label"; printf '%s\n' "$out" | sed 's/^/      /'; fail=$((fail + 1))
  fi
}

# last <jq filter>: applies the filter to the last request the fake API got.
last() { tail -n 1 "$WO_API_DIR/log.jsonl" | jq -c "$1"; }

# plan_exit <dir> <vars...>: 0 means no changes, 2 means changes.
plan_exit() {
  local dir="$1"; shift
  (cd "$dir" && terraform plan -detailed-exitcode -no-color "$@" >/dev/null 2>&1)
  echo $?
}
apply() {
  local dir="$1"; shift
  (cd "$dir" && terraform apply -auto-approve -no-color "$@" >"$WO_API_DIR/apply.log" 2>&1) || cat "$WO_API_DIR/apply.log"
}
secrets_in_state() {
  (cd "$1" && terraform show -json) | grep -oE "$2" | sort -u | tr '\n' ' '
}

echo "--- PUT resource, one root wo_version ---"
put="$here/put"
rm -f "$put/terraform.tfstate" "$put/terraform.tfstate.backup"
h1='headers=[{name="Authorization",value="h-auth-1"}]'
h2='headers=[{name="X-Org",value="h-org-1"},{name="Authorization",value="h-auth-1"}]'

apply "$put" -var api_key=key-1 -var client_secret=cs-1 -var "$h1"
check "create sends every secret" '["POST","key-1","cs-1",["h-auth-1"]]' \
  "$(last '[.method,.body.api_key,.body.oauth.client_secret,[.body.headers[].value]]')"
check "state has the resource" '"hashicups_wo_put.this"' "$((cd "$put" && terraform show -json) | jq -c '.values.root_module.resources[0].address')"
check "state holds no secret" "" "$(secrets_in_state "$put" 'key-1|cs-1|h-auth-1')"
check "no drift after create" 0 "$(plan_exit "$put" -var api_key=key-1 -var client_secret=cs-1 -var "$h1")"
check "a new api_key_wo without a version bump plans nothing" 0 \
  "$(plan_exit "$put" -var api_key=key-2 -var client_secret=cs-1 -var "$h1")"

apply "$put" -var api_key=key-2 -var client_secret=cs-1 -var "$h1" -var wo_version=2
check "bumping wo_version sends every secret with PUT" '["PUT","key-2","cs-1",["h-auth-1"]]' \
  "$(last '[.method,.body.api_key,.body.oauth.client_secret,[.body.headers[].value]]')"

apply "$put" -var api_key=key-2 -var client_secret=cs-1 -var "$h2" -var wo_version=2
check "inserting a header at index 0 sends every element's secret" '["PUT",["X-Org","Authorization"],["h-org-1","h-auth-1"]]' \
  "$(last '[.method,[.body.headers[].name],[.body.headers[].value]]')"
check "no drift after the insert" 0 "$(plan_exit "$put" -var api_key=key-2 -var client_secret=cs-1 -var "$h2" -var wo_version=2)"

out=$(cd "$put" && terraform plan -no-color -var api_key=key-2 -var client_secret=cs-1 -var "$h2" -var wo_version=2 -var drop_versions=true 2>&1)
check_match "a list element's value_wo requires the root wo_version" \
  'Attribute "wo_version" must be specified when "headers\[0\]\.value_wo" is specified' "$out"
check_match "the nested client_secret_wo requires the root wo_version" \
  'Attribute "wo_version" must be specified when "oauth\.client_secret_wo" is specified' "$out"

(cd "$put" && terraform destroy -auto-approve -no-color -var api_key=x -var client_secret=x -var "$h1" >/dev/null 2>&1)

echo
echo "--- PATCH resource, <attr>_wo_version next to each secret holder ---"
patch="$here/patch"
rm -f "$patch/terraform.tfstate" "$patch/terraform.tfstate.backup"
base=(-var db_password=db-1 -var kafka_password=kp-1 -var dbx_secret=dbx-1)

apply "$patch" "${base[@]}"
check "create sends every secret" '["POST","db-1","kp-1","ssl-key-1","dbx-1"]' \
  "$(last '[.method,.body.password,.body.authentication.password,.body.authentication.ssl_key,.body.databricks.authentication.client_secret]')"
check "state has the resource" '"hashicups_wo_patch.this"' "$((cd "$patch" && terraform show -json) | jq -c '.values.root_module.resources[0].address')"
check "state holds no secret" "" "$(secrets_in_state "$patch" 'db-1|kp-1|ssl-key-1|dbx-1')"
check "no drift after create" 0 "$(plan_exit "$patch" "${base[@]}")"

apply "$patch" -var db_password=db-1 -var kafka_password=kp-2 -var dbx_secret=dbx-1 -var authentication_wo_version=2
check "bumping authentication_wo_version sends only the authentication secrets" '["PATCH",false,"kp-2","ssl-key-1",false]' \
  "$(last '[.method,(.body|has("password")),.body.authentication.password,.body.authentication.ssl_key,(.body.databricks.authentication|has("client_secret"))]')"

apply "$patch" -var db_password=db-2 -var kafka_password=kp-2 -var dbx_secret=dbx-1 -var authentication_wo_version=2 -var password_wo_version=2
check "bumping password_wo_version sends only password" '["PATCH","db-2",false,false]' \
  "$(last '[.method,.body.password,(.body.authentication|has("password")),(.body.databricks.authentication|has("client_secret"))]')"

apply "$patch" -var db_password=db-2 -var kafka_password=kp-2 -var dbx_secret=dbx-1 -var authentication_wo_version=2 -var password_wo_version=2 -var username=kafka-user-2
check "changing only username sends no secret" '["PATCH","kafka-user-2",false,false]' \
  "$(last '[.method,.body.authentication.username,(.body|has("password")),(.body.authentication|has("password"))]')"
check "the API keeps the stored Kafka password" '"kp-2"' "$(jq -c '.["patch-kafka"].authentication.password' "$WO_API_DIR/store.json")"

apply "$patch" -var db_password=db-2 -var kafka_password=kp-2 -var dbx_secret=dbx-2 -var authentication_wo_version=2 -var password_wo_version=2 -var username=kafka-user-2 -var dbx_wo_version=2
check "bumping databricks.authentication_wo_version sends only that secret" '["PATCH","dbx-2",false,false]' \
  "$(last '[.method,.body.databricks.authentication.client_secret,(.body|has("password")),(.body.authentication|has("password"))]')"

out=$(cd "$patch" && terraform plan -no-color "${base[@]}" -var drop_versions=true 2>&1)
check_match "authentication.password_wo requires the sibling authentication_wo_version" \
  'Attribute "authentication_wo_version" must be specified when "authentication\.password_wo" is specified' "$out"
check_match "databricks.authentication.client_secret_wo requires databricks.authentication_wo_version" \
  'Attribute "databricks\.authentication_wo_version" must be specified when "databricks\.authentication\.client_secret_wo" is specified' "$out"

(cd "$patch" && terraform destroy -auto-approve -no-color "${base[@]}" >/dev/null 2>&1)

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
