# iXoSS Grafana dashboard

Enable the iXoSS metrics listener with `IXOSS_METRICS_BIND=0.0.0.0:9090`
when Prometheus and iXoSS share a Docker network. Keep the metrics port
reachable only by your scraper. Add a scrape job using the iXoSS service name
on that network:

```yaml
scrape_configs:
  - job_name: ixoss
    metrics_path: /metrics
    static_configs:
      - targets: ["ixoss:9090"]
```

In Grafana, configure a Prometheus data source and select **Dashboards → New
→ Import dashboard**. Upload [ixoss-overview.json](ixoss-overview.json). Use the
**Prometheus**, **Job**, and **Instance** selectors to choose which targets
to display. The example job name is `ixoss`.

- **Scrape targets up** measures whether Prometheus can reach the metrics
  listener. Application readiness is available separately at `/readyz`.
- **HTTP 5xx rate** uses all observed HTTP requests as its denominator.
  **Cache hit rate** uses `HIT`, `MISS`, and `COALESCED` responses and excludes
  `BYPASS`. An idle service may have no data for these ratios and the latency
  percentiles. Rate and latency panels need at least two scrapes.
- **Transform latency** measures time spent holding a processing slot. Use
  **Processing queue** to see how many requests are currently waiting for one.
