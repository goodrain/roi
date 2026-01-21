FROM nginx:alpine
ARG TARGETARCH
ENV TARGETARCH=${TARGETARCH}

RUN apk add --no-cache curl bash

COPY download.sh /tmp/download.sh
RUN chmod +x /tmp/download.sh && \
    bash /tmp/download.sh

COPY default.conf /etc/nginx/conf.d/default.conf
