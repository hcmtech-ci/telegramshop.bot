# Context contains only verified public release assets.
ARG RUNTIME_IMAGE
FROM ${RUNTIME_IMAGE}
ARG TARGETARCH
COPY --chown=10001:10001 linux-${TARGETARCH}-hcm /hcm
COPY --chown=10001:10001 data/ /data/
USER 10001:10001
ENTRYPOINT ["/hcm"]
CMD ["serve"]
