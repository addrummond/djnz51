unsigned int mix(unsigned int x, unsigned int y) {
    unsigned char j;
    y ^= KEY;
    for (j = 0; j < 3; ++j) {
        x = UPDATE_X;
        if (x < y)
            y = THEN_Y;
        else
            y = ELSE_Y;
        x ^= KEY;
    }
    return RESULT;
}
