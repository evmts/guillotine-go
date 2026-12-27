; Stack slots are numbered from zero at the bottom. h is the initial height.
(set-logic ALL)
(define-sort Word () (_ BitVec 256))
(declare-const stack (Array Int Word))
(declare-const h Int)
(declare-const a Int)
(declare-const b Int)
(declare-const live Int)
(assert (and (<= 1 a 16) (<= 1 b 16) (<= a h) (<= b (+ h 1))
             (<= (+ h 2) 1024) (<= 0 live) (< live h)))

; Execute two literal pushes of the words selected by the DUP instructions.
(define-fun once () (Array Int Word) (store stack h (select stack (- h a))))
(define-fun twice () (Array Int Word)
  (store once (+ h 1) (select once (- (+ h 1) b))))
(define-fun lhs () Word (select twice (+ h 1)))
(define-fun rhs () Word (select twice h))

; The scheduled instruction reads both operands from the original stack.
(define-fun low () Int (ite (= b 1) a (- b 1)))
(define-fun fusedL () Word (select stack (- h low)))
(define-fun fusedR () Word (select stack (- h a)))

; Witness both the special case and a pair of distinct operands.
(push)
(assert (= b 1))
(check-sat)
(pop)
(push)
(assert (and (= h 1022) (= a 16) (= b 16) (bvult lhs rhs)))
(check-sat)
(pop)

; Comparison, PUSH and JUMPI consume only the two temporary slots.
(assert (not (and (<= 1 low h)
                  (= lhs fusedL) (= rhs fusedR)
                  (= (bvult lhs rhs) (bvult fusedL fusedR))
                  (= (bvugt lhs rhs) (bvugt fusedL fusedR))
                  (= (= lhs rhs) (= fusedL fusedR))
                  (= (select twice live) (select stack live)))))
(check-sat)
