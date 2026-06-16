#!/bin/bash
cd /home/ubuntu/projects/photobooth/hermes
export $(grep -oP 'Environment="\K[^"]+' /etc/systemd/system/hermes-backend.service.d/override.conf)
python3 real_audit.py "$@"
