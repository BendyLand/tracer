import re
from enum import Enum

class Color(Enum):
    RED = 1

def slugify(s):
    return re.sub(r"\W+", "-", s)
