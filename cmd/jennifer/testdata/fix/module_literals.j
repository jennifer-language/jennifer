# The constructors 0.31.0 deprecates (M32.12) become their struct's empty
# literal, which the declared field defaults make the default.
import "barcode.j" as bc;
import "plot.j" as plot;
import "password.j" as password;
import "ical.j" as ical;

def o as bc.Options init bc.defaults();
$o.scale = 4;
def png as bytes init bc.png(bc.encode("qr", "x", bc.defaults()), $o);

def chart as plot.Options init plot.defaults();
def svg as string init plot.line([1.0, 2.0], [3.0, 4.0], plot.defaults( ));

def policy as password.Schema init password.withLength(password.schema(), 12, 20);
def cal as ical.Calendar init ical.calendar();
