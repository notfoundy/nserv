# shellcheck shell=bash
# The web interface, and Traefik in front of it if there is a domain name. See src/cmd/nserv-web/README.md.

cmd_web() {
    service_command web nserv-web "$@"
    if [[ "$1" == update && -f "$CONFIG_DIR/proxy.env" ]]; then
        detect_engine
        info "Updating Traefik"
        proxy pull --quiet || die "Pull failed, Traefik was left as is."
        start_proxy
    fi
}

proxy() {
    # Only this one: the password must stay out of the container.
    WEB_ADDR="$(sed -n "s/^WEB_ADDR=//p" "$CONFIG_DIR/web.env" | tail -n 1 | tr -d "\"'")" \
        engine compose --project-name nserv-proxy --env-file "$CONFIG_DIR/proxy.env" \
        --file "$INSTALL_DIR/proxy/compose.yml" "$@"
}

start_proxy() {
    info "Starting Traefik"
    # Otherwise, the container would keep the previous version of nserv.yml.
    proxy up --detach --force-recreate || die "Traefik does not start. Are the ports 80 and 443 free?"
}
