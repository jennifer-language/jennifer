# A function parameter that shares a global's name (M32.25) is renamed to
# <name>Arg: the parameter, its docblock @param, each use, a write (`=`, index, field,
# append), an interpolation slot and a func
# literal's capture included; a taken name gets a number; a constant-style
# parameter is left to a person. No version pragma is added.
use io;
def token as string init "g";
def tokenArg as string init "taken";
def count as int init 0;
def const LIMIT as int init 3;
func f(token as string, n as int) as string {
    def show as func init func() as string { return "[" + $token + "]"; };
    io.printf("{$token} %d %s\n", $n, $show());
    return $token + "!";
}
/**
 * Twice the count.
 * @param count {int} how many
 * @param countless {int} not renamed: another name
 * @return {int} the double
 */
func g(count as int, countless as int) as int { return $count * 2 + $countless; }
def steps as int init 0;
def xs as list of int init [0];
func collatz(steps as int, xs as list of int) as int {
    while ($steps > 1) {
        $steps = $steps - 1;
        $xs[0] = $steps;
        $xs[] = 1;
    }
    return $steps + $xs[0];
}
func h(LIMIT as int) as int { return LIMIT; }
io.printf("%s %d %d %s %d\n", f("x", 1), g(4, 0), h(2), $tokenArg, collatz(8, [5]));
