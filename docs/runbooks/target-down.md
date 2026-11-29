# Monitoring target down

1. Confirm the target still exists in `prometheus/targets/domainry.json`.
2. Check the shared Docker network and the target ops listener.
3. Query `/ready` separately from `/metrics`; a live process can still have a
   broken metrics provider.
4. Keep all missing capacity and SLO values `unknown` until a fresh scrape is
   observed. Never replace missing samples with zero.

## Discovery

If all targets disappear together, verify the mounted file-SD directory and
Prometheus configuration reload before investigating individual services.
