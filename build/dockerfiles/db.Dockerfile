FROM postgres:18

ENV POSTGRES_USER=root POSTGRES_DB=colors

COPY --chmod=0644 init/db.sql init/test_db.sql /docker-entrypoint-initdb.d/
