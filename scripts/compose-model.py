#!/usr/bin/env python3
"""Emit only public topology fields from Compose's in-memory resolved model."""
import json
import sys

model=json.load(sys.stdin)
public={}
for name,service in model.get('services',{}).items():
    public[name]={
        'ports':[{key:port[key] for key in ('host_ip','published','target','protocol') if key in port} for port in service.get('ports',[])],
        'network_mode':service.get('network_mode',''),
        'environment':{key:value for key,value in service.get('environment',{}).items() if key in ('CAX_SYNTHETIC_PROFILE','CAX_ALLOW_FIXTURE','FIXTURE_ISSUER')},
    }
print(json.dumps({'services':public,'credentials':'omitted','subjects':'omitted'}))
