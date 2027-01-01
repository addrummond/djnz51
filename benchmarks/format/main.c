#include "format.h"

volatile uint8_t command;
volatile uint8_t sample;
volatile uint8_t response;
static uint8_t request;

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else {
            response = format_request(request, sample);
        }
    }
}
