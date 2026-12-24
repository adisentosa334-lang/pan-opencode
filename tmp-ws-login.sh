#!/bin/sh
# one-shot: Windscribe login + connect as wsuser
su - wsuser -c 'export XDG_RUNTIME_DIR=/run/user/1001; windscribe-cli login "test145431@gmail.com" "!#UGDzJo7H@Yn6["; echo LOGIN_RC=$?; windscribe-cli connect best; echo CONNECT_RC=$?; windscribe-cli status' 2>&1 | tail -20
