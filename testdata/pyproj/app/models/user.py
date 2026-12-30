from ..util import slugify, Color

class User:
    def __init__(self, name):
        self.slug = slugify(name)

class Team:
    """unrelated to User"""
    def members(self): return []

def team_color():
    return Color.RED

def make_team():
    return Team()
