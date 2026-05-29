#!/bin/bash
echo '{"name":"queue.depth","value":42,"ts":'$(date +%s)',"queue":"payments"}'
echo '{"name":"queue.latency_ms","value":12.5,"ts":'$(date +%s)',"queue":"payments"}'
