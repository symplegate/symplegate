# The image holds the program and nothing else. The pod sets the user and mounts the
# directories. Docker Compose needs the health check.
FROM scratch
COPY request-tag /request-tag
ENTRYPOINT ["/request-tag"]
HEALTHCHECK CMD ["/request-tag", "--probe"]
