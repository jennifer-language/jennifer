# webapi.install, deprecated in 0.31.0 (M32.17), becomes webapi.attach without
# the guard function: attach builds the guard itself.
import "webapi.j" as webapi;
import "web.j" as web;

func ping(ctx as web.Context) {
    web.text($ctx, 200, "pong");
}

def api as webapi.Api init webapi.new();
$api = webapi.mount($api, 1, "/v1");
$api = webapi.get($api, "/ping", ping, webapi.public());
func apiGuard(ctx as web.Context) { return webapi.guard($api, $ctx); }
def app as web.App init web.new();
$app = webapi.install($api, $app, apiGuard);
$app = webapi.install(
    $api,
    $app,
    apiGuard
);
