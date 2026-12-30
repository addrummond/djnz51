#ifndef DJNZ51_H_INCLUDED
#define DJNZ51_H_INCLUDED

#ifdef __DJNZ51__
#define djnz51_metadata(...) __djnz51_metadata(__VA_ARGS__)
#define djnz51_consteval_assert(...) __djnz51_consteval_assert(__VA_ARGS__)
#else
#define djnz51_metadata(...) ((void)0)
#define djnz51_consteval_assert(...) ((void)0)
#endif

#define djnz51_nop __djnz51_nop
#define djnz51_irq_save __djnz51_irq_save
#define djnz51_irq_restore __djnz51_irq_restore
#define djnz51_parity __djnz51_parity
#define djnz51_test_and_clear __djnz51_test_and_clear

#endif
