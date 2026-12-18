# M32.26: serial and net keep one name per operation with every setting in
# one options struct. The positional baud and open's second name, startTLS's
# TLSOptions and its second name, and connectTLS are rewritten; the current
# forms are left alone.
use serial;
use net;

def port as serial.Port init serial.open("/dev/ttyUSB0", 19200);
def port2 as serial.Port init serial.openWith("/dev/ttyS1", serial.Options{baud: 57600, parity: "even"});
def port3 as serial.Port init serial.open("/dev/ttyUSB2");
def port4 as serial.Port init serial.open("/dev/ttyUSB3", serial.Options{baud: 4800});
def baud as int init 38400;
def port5 as serial.Port init serial.open("/dev/ttyUSB4", $baud);

def tls as net.TLSOptions init net.TLSOptions{skipVerify: true};
def c as net.Conn init net.connect("mail.example.org:587");
$c = net.startTLS($c, net.TLSOptions{minVersion: "1.3"});
$c = net.startTLS($c, $tls);
$c = net.startTLSWith($c, net.ConnectOptions{timeoutMs: 5000, tlsOptions: $tls});
$c = net.startTLS($c);
$c = net.startTLS($c, net.ConnectOptions{timeoutMs: 5000});

def d as net.Conn init net.connectTLS("example.org:443");
def e as net.Conn init net.connectTLS("example.org:443", $tls);
def f as net.Conn init net.connect("example.org:443", net.ConnectOptions{tls: true});
