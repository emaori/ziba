ARG BROWSER_IMAGE=ziba-browser:zsy79
FROM ${BROWSER_IMAGE}
COPY fail-recovery.mjs /app/bench/fail-recovery.mjs
ENTRYPOINT ["node", "/app/bench/fail-recovery.mjs"]
