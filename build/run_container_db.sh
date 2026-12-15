#!/usr/bin/env bash

port=12345
while getopts 'p:' flag; do
  case ${flag} in
    p) port=${OPTARG};;
  esac
done


echo [DATABASE] The published port of the container is ${port}

docker build --rm -t colors-db -f dockerfiles/db.Dockerfile .. && \
docker run -d \
           --network=opg-net \
           --network-alias=colors-db \
           --restart=always \
           -p ${port}:5432 \
           -e POSTGRES_PASSWORD=root \
           --name colors-db colors-db >> ~/docker.log && \
echo [DATABASE] Database is now running at: ${port}
