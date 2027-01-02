# Image for `make integration`: Go plus iproute2 and nftables to test real network namespaces, and
# ping and arping for the install-netns.sh that fwcheck netns writes.
# Its build context is only what git tracks or would track (see Makefile), never .env or export/.
FROM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends iproute2 nftables iputils-ping iputils-arping >/dev/null && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
CMD sh internal/run/testdata/netns-setup.sh && FWCHECK_NETNS_TEST=1 go test -count=1 -run 'TestLinuxSystem|TestInstallScript' -v ./internal/run ./internal/netns
