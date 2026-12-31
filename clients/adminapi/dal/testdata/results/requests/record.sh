#!/usr/bin/env bash
# Writes the test products to a shop and saves its three responses in
# ../<Shopware version>/. Use a shop that can be thrown away: it writes data.
# Usage: ./record.sh <shop URL> <Shopware version>
# Example: ./record.sh http://localhost:8000 6.7.17.1
# Login: SHOP_USER and SHOP_PASSWORD, by default admin / shopware.
set -euo pipefail

shop=${1:?shop URL is missing}
version=${2:?Shopware version is missing}
here=$(cd "$(dirname "$0")" && pwd)
target=$(dirname "$here")/$version

login=$(jq -n --arg user "${SHOP_USER:-admin}" --arg password "${SHOP_PASSWORD:-shopware}" \
  '{grant_type: "password", client_id: "administration", scopes: "write", username: $user, password: $password}')
token=$(curl -sS --fail-with-body -H 'Content-Type: application/json' \
  -d "$login" "$shop/api/oauth/token" | jq -er .access_token)

# post <path> <body file>: prints the response, also when the shop refuses the request.
post() {
  local response
  if ! response=$(curl -sS --fail-with-body -H "Authorization: Bearer $token" \
    -H 'Content-Type: application/json' -H 'Accept: application/json' \
    --data-binary "@$2" "$shop$1"); then
    printf '%s refused: %s\n' "$2" "$response" >&2
    return 1
  fi
  printf '%s\n' "$response"
}

running=$(curl -sS --fail-with-body -H "Authorization: Bearer $token" -H 'Accept: application/json' \
  "$shop/api/_info/version" | jq -er .version)
if [ "$running" != "$version" ]; then
  echo "the shop runs $running, not $version" >&2
  exit 1
fi

post /api/_action/sync "$here/data.json" > /dev/null
mkdir -p "$target"
for name in empty metrics buckets; do
  response=$(post /api/search/product "$here/$name.json")
  printf '%s\n' "$response" > "$target/$name.json"
  echo "saved $target/$name.json"
done
