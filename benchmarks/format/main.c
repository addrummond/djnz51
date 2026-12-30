#include "format.h"

volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
static unsigned char request;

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
