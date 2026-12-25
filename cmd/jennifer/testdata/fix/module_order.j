# The functions and fields 0.31.0 deprecates for ones that follow the
# argument-order and duration-naming stances.
use fs;
import "acme.j" as acme;
import "bloom.j" as bloom;
import "http.j" as http;
import "jwt.j" as jwt;
import "label.j" as label;
import "mime.j" as mime;
import "mqtt.j" as mqtt;
import "orm.j" as orm;
import "plot.j" as plot;
import "ratelimit.j" as ratelimit;
import "screen.j" as scr;
import "totp.j" as totp;
import "web.j" as web;
import "webhook.j" as hook;

def body as string init fs.readString("body");
def sent as string init hook.stripeSign("secret", $body, 1700000000);
def ok as bool init hook.stripeVerify("secret", $body, $sent, 300, 1700000000);
$sent = hook.slackSign("secret", $body, 5);
$ok = hook.slackVerify("secret", $body, 5, $sent, 300, 5);
$sent = hook.timestampedSign("sha256", "hex", "secret", $body, 5);
$ok = hook.timestampedVerify("sha256", "hex", "secret", $body, 5, $sent, 300, 5);
# Two calls would run in the other order: listed.
$sent = hook.stripeSign(fs.readString("key"), fs.readString("body"), 5);

def page as http.Response init http.sendDigest(
    "GET",
    "https://example.test/",
    {},
    "",
    http.defaultOptions(),
    "user",
    "password");

def l as label.Label init label.new(50.0, 30.0);
$l = label.text($l, 5.0, 6.0, label.TextOptions{points: 10}, "Hello");
$l = label.barcode($l, "code128", 5.0, 15.0, label.BarcodeOptions{}, "12345678");

def parts as list of mime.Part init [mime.text("text/plain", "a")];
def mail as mime.Part init mime.multipart("mixed", "b1", $parts);
def drop as string init orm.dropIndex("by_name", "people", orm.Dialect.Postgres);
def written as string init plot.save(plot.line([1.0, 2.0], [3.0, 4.0]), "a.svg");
def buf as scr.Buffer init scr.newScreen(24, 80);
def uri as string init totp.uri("ACME", "me", "JBSWY3DPEHPK3PXP");
$uri = totp.uri("ACME", "me", "JBSWY3DPEHPK3PXP", totp.Options{digits: 8});

def c as acme.Client;
def authz as acme.Authorization init acme.pollAuthorization($c, "https://ca.test/a", 2000, 30);
def order as acme.Order init acme.finalize($c, acme.Order{}, fs.readBytes("csr"), 2000, 30);

def m as mqtt.Client init mqtt.connect(mqtt.Options{host: "localhost"});
mqtt.publishRetain($m, "a", "on", true);
mqtt.publishBytesRetain($m, "a", fs.readBytes("x"), true);
mqtt.publishQos1($m, "a", fs.readBytes("x"), false);

def seen as bloom.Filter init bloom.merge(bloom.new(64, 3), bloom.new(64, 3));

def key as bytes init fs.readBytes("key");
jwt.verifyLeeway("HS256", "token", $key, 60);
def policy as jwt.Policy init jwt.Policy{iss: "me", leeway: 30};
$policy.leeway = 60;

def cookie as web.CookieOptions init web.CookieOptions{path: "/", maxAge: 3600};
def cors as web.CorsOptions init web.CorsOptions{maxAge: 600};
$cors.maxAge = 60;

func hit(lim as ratelimit.Limiter) as int {
    def r as ratelimit.Result init ratelimit.check($lim, "k");
    return $r.retryAfter + $r.resetSeconds + $lim.window;
}
