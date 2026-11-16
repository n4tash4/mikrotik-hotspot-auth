
FROM scratch
COPY hotspot-auth-linux-arm64 /hotspot-auth

EXPOSE 80 443
ENTRYPOINT ["/hotspot-auth"]
