#include <mach/mach_time.h>
#include <stdio.h>
#include <stdint.h>
#include <time.h>
#include <unistd.h>
static uint64_t ticks_ms(void) {
    mach_timebase_info_data_t scale;
    mach_timebase_info(&scale);
    return (uint64_t)((__uint128_t)mach_continuous_time()*scale.numer/scale.denom/1000000);
}
int main(void) {
    uint64_t start=ticks_ms();
    usleep(100000);
    uint64_t elapsed=ticks_ms()-start;
    printf("elapsed_ms=%llu uptime_ms=%llu signed32=%d real_time=%lld\n",elapsed,start,(int32_t)start,(long long)time(NULL));
    return (int32_t)start<0 || elapsed<88 || elapsed>400;
}
