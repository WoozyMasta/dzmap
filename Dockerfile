FROM docker.io/golang:1-trixie AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN ["go", "mod", "download"]
COPY . ./
RUN ["make", "build"]
RUN echo "dzmap:x:1000:1000:dzmap:/:/sbin/nologin" > ./passwd && \
    echo "dzmap:x:1000:" > ./group

# create root fs
FROM scratch AS rootfs

COPY --from=build /src/group /etc/group
COPY --from=build /src/passwd /etc/passwd
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /src/build/dzmap /bin/dzmap
COPY config.yaml /etc/dzmap/config.yaml
WORKDIR /maps

# final image
FROM scratch

USER 1000
WORKDIR /
ENV PATH=/bin \
    DZMAP_CACHE_DIR=/maps \
    DZMAP_CONFIG=/etc/dzmap/config.yaml
COPY --from=rootfs --chown=1000:1000 / /
ENTRYPOINT ["/bin/dzmap"]
CMD ["serve"]
