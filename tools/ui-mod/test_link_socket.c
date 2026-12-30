/* Bounded TCP failure detection for Engine Link sockets (#360).
 * cc -std=gnu11 -O1 -g -Wall -Wextra -Werror -fsanitize=address,undefined
 *    -o /tmp/test_link_socket tools/ui-mod/test_link_socket.c -ldl -lpthread */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <arpa/inet.h>
#include <assert.h>
#include <fcntl.h>
#include <sys/un.h>

static int opt_int(int fd, int level, int name) {
    int value = 0;
    socklen_t len = sizeof value;
    assert(!getsockopt(fd, level, name, &value, &len));
    return value;
}

static int inet_listener(struct sockaddr_in *addr) {
    int listener = socket(AF_INET, SOCK_STREAM, 0);
    assert(listener >= 0);
    int on = 1;
    assert(!setsockopt(listener, SOL_SOCKET, SO_REUSEADDR, &on, sizeof on));
    *addr = (struct sockaddr_in){.sin_family = AF_INET, .sin_port = 0, .sin_addr = {htonl(INADDR_LOOPBACK)}};
    assert(!bind(listener, (struct sockaddr *)addr, sizeof *addr));
    socklen_t addr_len = sizeof *addr;
    assert(!getsockname(listener, (struct sockaddr *)addr, &addr_len));
    assert(!listen(listener, 4));
    return listener;
}

static int inet_client(const struct sockaddr_in *addr) {
    int client = socket(AF_INET, SOCK_STREAM, 0);
    assert(client >= 0);
    assert(!connect(client, (const struct sockaddr *)addr, sizeof *addr));
    return client;
}

static void test_tcp_and_accept4(void) {
    struct sockaddr_in addr;
    int listener = inet_listener(&addr);
    int client = inet_client(&addr);
    int peer = accept(listener, NULL, NULL);
    assert(peer >= 0);
    assert(opt_int(client, SOL_SOCKET, SO_KEEPALIVE) == 1);
    assert(opt_int(peer, SOL_SOCKET, SO_KEEPALIVE) == 1);
#ifdef TCP_KEEPIDLE
    assert(opt_int(client, IPPROTO_TCP, TCP_KEEPIDLE) == 15);
#endif
#ifdef TCP_KEEPINTVL
    assert(opt_int(client, IPPROTO_TCP, TCP_KEEPINTVL) == 5);
#endif
#ifdef TCP_KEEPCNT
    assert(opt_int(client, IPPROTO_TCP, TCP_KEEPCNT) == 4);
#endif
#ifdef TCP_USER_TIMEOUT
    // None: Linux counts it from an older hiccup and ends a connection at the second lost packet (#606)
    assert(opt_int(client, IPPROTO_TCP, TCP_USER_TIMEOUT) == 0);
    assert(opt_int(peer, IPPROTO_TCP, TCP_USER_TIMEOUT) == 0);
#endif
    close(peer);
    close(client);

    client = inet_client(&addr);
    errno = 0;
    peer = accept4(listener, NULL, NULL, SOCK_CLOEXEC | SOCK_NONBLOCK);
    assert(peer >= 0);
    assert(errno == 0);
    assert(opt_int(peer, SOL_SOCKET, SO_KEEPALIVE) == 1);
    close(peer);
    close(client);
    close(listener);
}

static void test_nonblocking_connect_errno(void) {
    struct sockaddr_in addr;
    int listener = inet_listener(&addr);
    int client = socket(AF_INET, SOCK_STREAM, 0);
    assert(client >= 0);
    int flags = fcntl(client, F_GETFL, 0);
    assert(flags >= 0 && !fcntl(client, F_SETFL, flags | O_NONBLOCK));
    errno = 0;
    int rc = connect(client, (const struct sockaddr *)&addr, sizeof addr);
    if (rc == -1) {
        assert(errno == EINPROGRESS || errno == EALREADY);
        int saved = errno;
        assert(opt_int(client, SOL_SOCKET, SO_KEEPALIVE) == 1);
        assert(errno == saved);
    } else {
        assert(rc == 0);
        assert(errno == 0);
        assert(opt_int(client, SOL_SOCKET, SO_KEEPALIVE) == 1);
    }
    close(client);
    close(listener);
}

static void test_non_tcp_sockets(void) {
    char path[sizeof(((struct sockaddr_un *)0)->sun_path)];
    snprintf(path, sizeof path, "/tmp/enginex-link-%ld.sock", (long)getpid());
    unlink(path);
    int listener = socket(AF_UNIX, SOCK_STREAM, 0);
    assert(listener >= 0);
    struct sockaddr_un addr = {.sun_family = AF_UNIX};
    snprintf(addr.sun_path, sizeof addr.sun_path, "%s", path);
    assert(!bind(listener, (struct sockaddr *)&addr, sizeof addr));
    assert(!listen(listener, 1));
    int client = socket(AF_UNIX, SOCK_STREAM, 0);
    assert(client >= 0);
    errno = 0;
    assert(!connect(client, (struct sockaddr *)&addr, sizeof addr));
    assert(errno == 0);
    assert(opt_int(client, SOL_SOCKET, SO_KEEPALIVE) == 0);
    int peer = accept(listener, NULL, NULL);
    assert(peer >= 0);
    assert(opt_int(peer, SOL_SOCKET, SO_KEEPALIVE) == 0);
    close(peer);
    close(client);
    close(listener);
    unlink(path);

    int udp = socket(AF_INET, SOCK_DGRAM, 0);
    assert(udp >= 0);
    struct sockaddr_in udp_addr = {.sin_family = AF_INET, .sin_port = htons(9), .sin_addr = {htonl(INADDR_LOOPBACK)}};
    errno = E2BIG;
    assert(!connect(udp, (struct sockaddr *)&udp_addr, sizeof udp_addr));
    assert(errno == E2BIG);
    assert(opt_int(udp, SOL_SOCKET, SO_KEEPALIVE) == 0);
    close(udp);
}

static void test_non_engine_skip(void) {
    struct sockaddr_in addr;
    int listener = inet_listener(&addr);
    int client = socket(AF_INET, SOCK_STREAM, 0);
    assert(client >= 0);
    hook_test_engine = 0;
    errno = EAGAIN;
    assert(!connect(client, (const struct sockaddr *)&addr, sizeof addr));
    assert(errno == EAGAIN);
    assert(opt_int(client, SOL_SOCKET, SO_KEEPALIVE) == 0);
    hook_test_engine = 1;
    close(client);
    close(listener);
}

static void test_link_tcp_feature_disable(void) {
    char conf[] = "/tmp/enginex-link-tcp-XXXXXX";
    int fd = mkstemp(conf);
    assert(fd >= 0);
    assert(write(fd, "link-tcp\n", 9) == 9);
    assert(!close(fd));

    const char *prev_path = hf_path;
    hf_path = conf;
    hf_reload();
    assert(!hf_on(HF_LINK_TCP));

    struct sockaddr_in addr;
    int listener = inet_listener(&addr);
    int client = socket(AF_INET, SOCK_STREAM, 0);
    assert(client >= 0);
    errno = ENOENT;
    assert(!connect(client, (const struct sockaddr *)&addr, sizeof addr));
    assert(errno == ENOENT);
    assert(opt_int(client, SOL_SOCKET, SO_KEEPALIVE) == 0);
    int peer = accept(listener, NULL, NULL);
    assert(peer >= 0);
    assert(opt_int(peer, SOL_SOCKET, SO_KEEPALIVE) == 0);
    close(peer);
    close(client);

    client = inet_client(&addr);
    assert(opt_int(client, SOL_SOCKET, SO_KEEPALIVE) == 0);
    peer = accept4(listener, NULL, NULL, SOCK_CLOEXEC);
    assert(peer >= 0);
    assert(opt_int(peer, SOL_SOCKET, SO_KEEPALIVE) == 0);
    close(peer);
    close(client);
    close(listener);

    unlink(conf);
    hf_path = prev_path;
    hf_reload();
    assert(hf_on(HF_LINK_TCP));
}

int main(void) {
    hf_path = "/dev/null";
    hf_reload();
    test_tcp_and_accept4();
    test_nonblocking_connect_errno();
    test_non_tcp_sockets();
    test_non_engine_skip();
    test_link_tcp_feature_disable();
    puts("link TCP bounds and socket guards: PASS");
    return 0;
}
