FROM docker.io/library/alpine:3.23
RUN apk add --no-cache ca-certificates
COPY rggr /usr/local/bin/rggr
COPY source.tar.gz /usr/share/doc/readarr-metadata/source.tar.gz
LABEL org.opencontainers.image.source="https://github.com/rdehne1607/readarr-metadata"
ENV UPSTREAM=www.goodreads.com PORT=8788
USER 1000:1000
EXPOSE 8788
ENTRYPOINT ["/usr/local/bin/rggr","serve"]
