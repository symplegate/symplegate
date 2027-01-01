# The image holds the program and nothing else. The pod sets the user and mounts the
# directories. Docker Compose needs the health check.
FROM scratch
COPY json-depth-limit /json-depth-limit
ENTRYPOINT ["/json-depth-limit"]
HEALTHCHECK CMD ["/json-depth-limit", "--probe"]
