#!/bin/bash
cat <<'EOF'
# HELP http_requests_total Total HTTP requests
# TYPE http_requests_total counter
http_requests_total{method="get",code="200"} 1234
http_requests_total{method="post",code="201"} 56
# HELP process_memory_bytes Current memory usage
# TYPE process_memory_bytes gauge
process_memory_bytes 104857600
EOF
