# AdaptiveLoad Phase 4 benchmark results

90 completed trials. Machine details and settings are in `environment.json`. Exact proxy configurations, per-trial counts, and fault timestamps accompany this report.

## Strategy comparison

Values are means ± sample standard deviations across trials. P50, P95, and P99 are per-trial successful-response latency estimates in milliseconds. Trials with no successes contribute to throughput and errors only. P95 improvement is `100 × (round-robin mean − strategy mean) / round-robin mean`. Positive values indicate a lower P95. Compare error and unserved rates alongside latency.

| Workload | Strategy | Trials | Offered req/s | Achieved req/s | P50 ms | P95 ms | P99 ms | Error % | Unserved % | P95 improvement |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| equal | round_robin | 5 | 80.00 ± 0.00 | 75.60 ± 4.36 | 9.42 ± 0.28 | 32.87 ± 16.73 | 101.17 ± 82.27 | 0.00 ± 0.00 | 5.00 ± 4.64 | +0.00% |
| equal | least_connections | 5 | 80.00 ± 0.00 | 77.90 ± 2.86 | 9.52 ± 0.28 | 24.78 ± 13.30 | 42.60 ± 22.97 | 0.00 ± 0.00 | 2.62 ± 3.57 | +24.61% |
| equal | ewma | 5 | 80.00 ± 0.00 | 78.80 ± 1.89 | 9.42 ± 0.28 | 19.66 ± 3.50 | 32.15 ± 9.49 | 0.00 ± 0.00 | 1.50 ± 2.36 | +40.19% |
| slow_backend | round_robin | 5 | 80.00 ± 0.00 | 72.10 ± 13.25 | 11.26 ± 2.32 | 79.46 ± 27.22 | 170.39 ± 189.98 | 0.59 ± 1.33 | 8.75 ± 16.87 | +0.00% |
| slow_backend | least_connections | 5 | 80.00 ± 0.00 | 78.50 ± 1.62 | 10.03 ± 0.69 | 65.13 ± 4.20 | 76.59 ± 11.91 | 0.00 ± 0.00 | 1.38 ± 1.90 | +18.04% |
| slow_backend | ewma | 5 | 80.00 ± 0.00 | 72.40 ± 5.42 | 10.03 ± 1.00 | 44.44 ± 17.82 | 132.71 ± 102.42 | 0.00 ± 0.00 | 9.25 ± 6.78 | +44.07% |
| unequal_capacity | round_robin | 5 | 80.00 ± 0.00 | 62.30 ± 1.82 | 57.75 ± 0.92 | 403.05 ± 24.85 | 488.24 ± 7.33 | 16.74 ± 2.62 | 19.62 ± 1.51 | +0.00% |
| unequal_capacity | least_connections | 5 | 80.00 ± 0.00 | 74.80 ± 3.70 | 57.75 ± 0.92 | 118.78 ± 15.33 | 135.17 ± 33.28 | 0.00 ± 0.00 | 3.25 ± 4.45 | +70.53% |
| unequal_capacity | ewma | 5 | 80.00 ± 0.00 | 77.10 ± 1.24 | 57.34 ± 0.00 | 86.83 ± 10.99 | 110.59 ± 13.58 | 0.00 ± 0.00 | 1.12 ± 1.56 | +78.46% |
| terminated | round_robin | 5 | 80.00 ± 0.00 | 76.20 ± 3.46 | 9.62 ± 0.92 | 22.94 ± 15.19 | 59.49 ± 53.37 | 1.54 ± 0.31 | 4.50 ± 3.91 | +0.00% |
| terminated | least_connections | 5 | 80.00 ± 0.00 | 77.40 ± 1.02 | 9.32 ± 0.23 | 27.65 ± 13.15 | 42.39 ± 16.44 | 1.53 ± 0.34 | 3.25 ± 1.28 | -20.54% |
| terminated | ewma | 5 | 80.00 ± 0.00 | 78.50 ± 3.35 | 9.32 ± 0.23 | 17.82 ± 14.21 | 27.75 ± 28.22 | 0.00 ± 0.00 | 1.88 ± 4.19 | +22.32% |
| bursty | round_robin | 5 | 80.00 ± 0.00 | 67.70 ± 7.72 | 10.14 ± 1.51 | 49.15 ± 30.54 | 96.26 ± 41.92 | 0.00 ± 0.00 | 15.38 ± 9.65 | +0.00% |
| bursty | least_connections | 5 | 80.00 ± 0.00 | 73.80 ± 2.66 | 9.52 ± 0.28 | 30.92 ± 10.60 | 62.67 ± 18.80 | 0.00 ± 0.00 | 7.75 ± 3.32 | +37.08% |
| bursty | ewma | 5 | 80.00 ± 0.00 | 68.90 ± 11.70 | 12.49 ± 5.64 | 45.36 ± 33.69 | 62.46 ± 46.26 | 0.00 ± 0.00 | 13.88 ± 14.63 | +7.71% |
| recovery | round_robin | 5 | 80.00 ± 0.00 | 77.60 ± 1.24 | 9.62 ± 0.23 | 16.89 ± 3.07 | 40.34 ± 12.70 | 1.40 ± 0.28 | 3.00 ± 1.56 | +0.00% |
| recovery | least_connections | 5 | 80.00 ± 0.00 | 77.30 ± 2.71 | 9.52 ± 0.28 | 20.07 ± 9.48 | 38.30 ± 29.51 | 1.53 ± 0.33 | 3.38 ± 3.38 | -18.79% |
| recovery | ewma | 5 | 80.00 ± 0.00 | 76.90 ± 4.46 | 9.42 ± 0.28 | 16.28 ± 8.35 | 25.80 ± 18.29 | 1.12 ± 1.03 | 3.62 ± 5.03 | +3.64% |

## Fault observations

Detection is elapsed time to observed active-health exclusion. Convergence is elapsed time to the last routing assignment before exclusion, or zero when the last assignment preceded injection. Routing can stop assigning traffic before active probes detect the failure. Resumption is measured from restoration to the first observer snapshot showing a new assignment. A dash means no observation.

| Workload | Strategy | First client failure ms (n) | Detection ms (n) | Convergence ms (n) | Resumption ms (n) | Errors before detection | No-backend rejections |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| terminated | round_robin | 25.61 ± 0.53 (5) | 110.73 ± 28.86 (5) | 77.76 ± 20.17 (5) | — (0) | 12 | 0 |
| terminated | least_connections | 19.95 ± 9.95 (5) | 104.80 ± 33.72 (5) | 69.70 ± 10.80 (5) | — (0) | 12 | 0 |
| terminated | ewma | — (0) | 104.63 ± 26.05 (5) | 0.00 ± 0.00 (5) | — (0) | 0 | 0 |
| recovery | round_robin | 40.20 ± 13.74 (5) | 102.21 ± 22.97 (5) | 71.39 ± 10.44 (5) | 117.78 ± 19.20 (5) | 11 | 0 |
| recovery | least_connections | 33.30 ± 10.89 (5) | 103.29 ± 28.43 (5) | 75.61 ± 14.98 (5) | 113.51 ± 22.88 (5) | 11 | 0 |
| recovery | ewma | 31.04 ± 15.07 (3) | 110.24 ± 32.59 (5) | 27.06 ± 26.62 (5) | 169.55 ± 67.85 (4) | 9 | 0 |

## Limits

The generator, proxy, and mocks share a local host. Loopback traffic and synthetic mock work do not represent a distributed deployment. The generator and proxy share a Go runtime. OS timer jitter and scheduling pressure can drop offered arrivals or delay fault observations. Latency buckets are approximate. Latencies exclude unsent arrivals, and successful-response P95 can improve when slower requests fail. These trials cover the configured load and timings only.
