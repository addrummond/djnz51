/* Accumulate samples in a three-byte total. */
#ifdef __C51__
#define SAMPLE_DATA data
#else
#define SAMPLE_DATA
#endif

#define ON_THRESHOLD 400U
#define OFF_THRESHOLD 320U
#define READING_CEILING 981U
#define READING_OK 0
#define READING_TOO_LONG 1
#define READING_COMPLETE 2
#define READING_ABOVE_CEILING 3

struct SampleBuffer {
    unsigned char max_scaled;
    unsigned char high;
    unsigned char mid;
    unsigned char low;
    unsigned int count;
    unsigned char status;
};

struct SampleBuffer SAMPLE_DATA adcbuf;
static unsigned char state;
static unsigned char exit_state;
static unsigned int reading;
static unsigned char scaled;
static unsigned char old_low;

volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
static unsigned char request;

static unsigned char process_reading(void) {
    if (reading > READING_CEILING)
        return READING_ABOVE_CEILING;
    if (state == 0) {
        if (reading <= ON_THRESHOLD) {
            exit_state = 1;
            return READING_OK;
        }
        ++state;
    } else if (reading <= OFF_THRESHOLD) {
        exit_state = 3;
        return READING_COMPLETE;
    }

    ++adcbuf.count;
    if (adcbuf.count == 0) {
        adcbuf.status = READING_TOO_LONG;
        return READING_TOO_LONG;
    }

    scaled = reading >> 3;
    if (scaled > adcbuf.max_scaled)
        adcbuf.max_scaled = scaled;

    old_low = adcbuf.low;
    adcbuf.low = old_low + scaled;
    if (adcbuf.low < old_low) {
        ++adcbuf.mid;
        if (adcbuf.mid == 0)
            ++adcbuf.high;
    }
    exit_state = 7;
    return adcbuf.status;
}

static void reset_buffer(void) {
    adcbuf.max_scaled = 0;
    adcbuf.high = 0;
    adcbuf.mid = 0;
    adcbuf.low = 0;
    adcbuf.count = 0;
    adcbuf.status = READING_OK;
    state = 0;
    exit_state = 0;
}

static unsigned char inspect_buffer(void) {
    if (request == 4)
        return adcbuf.max_scaled;
    if (request == 5)
        return adcbuf.high;
    if (request == 6)
        return adcbuf.mid;
    if (request == 7)
        return adcbuf.low;
    if (request == 8)
        return adcbuf.count >> 8;
    if (request == 9)
        return adcbuf.count;
    if (request == 10)
        return adcbuf.status;
    if (request == 11)
        return state;
    return exit_state;
}

static void seed_buffer(void) {
    if (request == 20)
        adcbuf.low = sample;
    else if (request == 21)
        adcbuf.mid = sample;
    else if (request == 22)
        adcbuf.high = sample;
    else if (request == 23)
        adcbuf.count = 65280U + sample;
    else
        adcbuf.count = sample;
}

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else if (request == 2) {
            reset_buffer();
            response = 0;
        } else if (request < 16) {
            response = inspect_buffer();
        } else if (request < 20) {
            reading = ((request & 3) << 8) + sample;
            response = process_reading();
        } else {
            seed_buffer();
            response = 0;
        }
    }
}
