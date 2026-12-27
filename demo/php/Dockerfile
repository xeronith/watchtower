# syntax=docker/dockerfile:1
# Build context: repository root.
FROM php:8.3-fpm-alpine

WORKDIR /var/www/html

# XHProf powers optional, runtime-controlled request profiling.
RUN apk add --no-cache --virtual .build-deps $PHPIZE_DEPS linux-headers \
    && pecl install xhprof-2.3.10 \
    && docker-php-ext-enable xhprof \
    && apk del .build-deps

# The demo app loads the same agent classes the Composer package ships.
COPY packages/laravel-agent/src ./agent/src
COPY demo/php/agent_boot.php ./agent_boot.php
COPY demo/php/selftest.php ./selftest.php
COPY demo/php/public ./public
COPY demo/php/php-fpm.conf /usr/local/etc/php-fpm.d/zz-watchtower.conf

EXPOSE 9000
