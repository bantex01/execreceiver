#!/bin/bash
echo '{"message":"service started","level":"info","ts":'$(date +%s)',"host":"web01"}'
echo '{"message":"disk usage high","level":"warn","ts":'$(date +%s)',"host":"web01","disk":"/var"}'
echo '{"message":"connection failed","level":"error","ts":'$(date +%s)',"host":"web01","service":"db"}'
