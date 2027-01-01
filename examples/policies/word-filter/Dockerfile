# The image holds the program and nothing else. The pod sets the user and mounts the
# directories. Docker Compose needs the health check.
FROM scratch
COPY word-filter /word-filter
ENTRYPOINT ["/word-filter"]
HEALTHCHECK CMD ["/word-filter", "--probe"]
