# Recorded search responses

The responses in the version folders were recorded on 2026-12-31 from fresh shops
(`system:install --basic-setup`, search through MySQL, not OpenSearch):

| Folder | Shopware |
| --- | --- |
| `6.6.0.0/` | 6.6.0.0, the lowest version the client supports |
| `6.7.17.1/` | 6.7.17.1, the latest 6.7 on 2026-12-31 |

They are not changed by hand. They were only indented with Go's `json.Indent`, which keeps
every value as it was sent; do not format them with `jq`, it can rewrite numbers.

## What is in `requests/`

- `data.json`: a sync request with six products, two manufacturers and one tax rate with
  fixed ids. All searches read only these products, so the demo data of a shop does not
  matter and every version returns the same numbers. Their text can differ: the minimum of
  `weight` is `"0.500"` in 6.6.0.0 and `"0.500000"` in 6.7.17.1.
- `empty.json`, `metrics.json`, `buckets.json`: the search bodies, built with the `dal`
  package.
- `record.sh`: logs in, checks the version of the shop, writes the products and saves the
  three responses. It needs `curl` and `jq` and can be run again on the same shop.

## Record again

Use a shop that can be thrown away, the script writes products:

    cd clients/adminapi/dal/testdata/results/requests
    ./record.sh http://localhost:8000 6.7.18.0

The login is `admin` / `shopware`, or `SHOP_USER` and `SHOP_PASSWORD`. The script saves each
response as it was sent, in one line; indent it in your editor. Then add the folder to
`versions` in `aggregation_result_test.go`.

## Known behaviour of Shopware

In `buckets.json`, `per-month` has two buckets with the key `2026-11`. When the nested
aggregation of a date histogram has buckets too or loads entities, Shopware groups the records by the interval
and the nested key. It then joins the groups that have the same earliest date, and formats that
date as the key at the end. The first November dates of the two manufacturers differ, so
November is there twice. With the same first date it would be one bucket with both
manufacturers. The `dal` documentation of `HistogramResult` says how to read such a result.
