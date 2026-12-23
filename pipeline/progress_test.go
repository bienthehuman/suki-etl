package pipeline

import "testing"

func TestTheCheckpointWaitsForEveryLowerBatch(t *testing.T) {
	p := newProgress()
	first := batch{number: p.begin(), through: 10}
	second := batch{number: p.begin(), through: 20}
	third := batch{number: p.begin(), through: 30}

	if checkpoint, moved := p.finish(third); moved {
		t.Errorf("the checkpoint moved to %d before the first two batches were saved", checkpoint)
	}
	if checkpoint, moved := p.finish(first); !moved || checkpoint != 10 {
		t.Errorf("after the first batch the checkpoint is %d (moved: %t), want 10", checkpoint, moved)
	}
	if checkpoint, moved := p.finish(second); !moved || checkpoint != 30 {
		t.Errorf("after the second batch the checkpoint is %d (moved: %t), want 30", checkpoint, moved)
	}
}

func TestSettlingGapsDoesNotMoveTheCheckpointBack(t *testing.T) {
	p := newProgress()
	read := batch{number: p.begin(), through: 10}
	settled := batch{number: p.begin()}

	p.finish(read)
	if checkpoint, moved := p.finish(settled); moved {
		t.Errorf("settling a gap moved the checkpoint to %d", checkpoint)
	}
}
