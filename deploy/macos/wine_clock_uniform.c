#include <mach/mach_time.h>
#include <stdint.h>

// WineCX uses the Apple continuous counter for both timeout deadlines and uptime.
static uint64_t game_uptime(void) {
    return mach_continuous_time() - 2147483648000000ULL;
}
__attribute__((used,section("__DATA,__interpose")))
static const struct { uint64_t (*local)(void); uint64_t (*system)(void); }
    game_clock = {game_uptime, mach_continuous_time};
